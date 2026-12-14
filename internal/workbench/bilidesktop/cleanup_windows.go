package bilidesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

var cleanupID = regexp.MustCompile("^[a-zA-Z0-9_-]{12,96}$")
var cleanupWork = regexp.MustCompile("^BV[a-zA-Z0-9]{10}$")
var errCleanup = errors.New("清理范围或评论已变化，请重新检索并确认")
var errCleanupBusy = errors.New("该账号正在执行空间清理，请先暂停或等待结束")
var errCleanupUnknown = errors.New("平台回执待核对，未自动重试。请先核对 B 站记录")

type cleanupInput struct {
	Action   string   `json:"action"`
	Account  string   `json:"account_mid"`
	Revision string   `json:"revision"`
	Work     string   `json:"bvid"`
	Root     string   `json:"root"`
	Target   string   `json:"target"`
	Page     int      `json:"page"`
	Size     int      `json:"page_size"`
	Authors  []string `json:"cleanup_authors"`
	Author   string   `json:"cleanup_author"`
	ByUID    bool     `json:"cleanup_by_uid"`
	Thread   bool     `json:"cleanup_thread"`
	Request  string   `json:"request_id"`
	Proof    string   `json:"proof"`
	ID       string   `json:"id"`
	Works    []string `json:"works"`
	UID      string   `json:"uid"`
	Block    bool     `json:"block_after"`
	Offset   int      `json:"offset"`
	Note     string   `json:"note"`
}
type cleanupReceipt struct {
	Job, Work, Root, Target, UID, Name, State string
	Observation, Note                         string
	Checked                                   int64
	At                                        int64
}
type cleanupData struct {
	Job      cleanupJob
	Receipts map[string]cleanupReceipt
	Next     time.Time
}
type cleanupSnapshot struct {
	AID, Login string
	Snap       bilibili.Snapshot
}
type cleanupRow struct {
	Work, AID, Root, ID, UID, Name, Identity string
	Children                                 map[string]string
}

func (r cleanupRow) key() string { return r.Work + "/" + r.ID }

// Serialize small, encrypted state changes. Never hold the state lock across a network request.
func (l *Library) cleanupState(ctx context.Context, mid string, change func(*cleanupData) error) (cleanupData, error) {
	var d cleanupData
	unlock, e := hostfile.Lock(filepath.Join(l.dir, "cleanup-state.lock"))
	if e != nil {
		return d, errStorage
	}
	defer unlock()
	db, e := l.open(ctx)
	if e != nil {
		return d, e
	}
	defer db.Close()
	at, e := l.cache(ctx, db, mid, "cleanup", "", &d, false)
	if e != nil {
		return d, e
	}
	if d.Receipts == nil {
		d.Receipts = map[string]cleanupReceipt{}
	}
	if change != nil {
		if e = change(&d); e != nil {
			return d, e
		}
		if time.Now().UnixMilli() < at {
			return d, errStorage
		}
		_, e = l.cache(ctx, db, mid, "cleanup", "", d, true)
	}
	return d, e
}

func (l *Library) RegisterCleanup(lifetime context.Context, mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cleanup", func(w http.ResponseWriter, r *http.Request) {
		var q cleanupInput
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		dec.DisallowUnknownFields()
		if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "清理请求格式无效", 400)
			return
		}
		a, e := l.session()
		if e != nil || a.MID == "" || a.MID != q.Account || a.Revision != q.Revision {
			http.Error(w, errChanged.Error(), 409)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
		out, e := l.cleanupRequest(ctx, lifetime, a, q)
		if !l.CurrentLogin(a.MID, a.Revision) {
			e = errChanged
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(out)
	})
}

func (l *Library) cleanupRequest(ctx, lifetime context.Context, a account, q cleanupInput) (any, error) {
	switch q.Action {
	case "pending", "inspect", "note":
		return l.reviewCleanup(ctx, a, q)
	case "history":
		d, e := l.cleanupState(ctx, a.MID, nil)
		if e != nil {
			return nil, e
		}
		return cleanupHistory(d, a.MID, q.Offset)
	case "comments", "thread":
		return l.cleanupPage(ctx, a, q)
	case "cleanup-check":
		if len(q.Authors) == 0 || len(q.Authors) > biliplatform.PageSize {
			return nil, errCleanup
		}
		nav, e := l.cleanupLogin(ctx, a)
		if e != nil {
			return nil, e
		}
		relations := map[string]string{}
		for i, uid := range q.Authors {
			if i > 0 {
				if e = cleanupWait(ctx, 1500*time.Millisecond); e != nil {
					return nil, e
				}
			}
			mark, _, e := l.cleanupRelation(ctx, a, uid, nav)
			if e != nil {
				return nil, e
			}
			relations[uid] = mark
		}
		return map[string]any{"relations": relations}, nil
	case "delete":
		return l.removeSelected(ctx, a, q)
	case "job", "start", "pause", "resume", "cancel":
		return l.cleanupCommand(ctx, lifetime, a, q)
	}
	return nil, errCleanup
}

func cleanupWait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func cleanupHistory(d cleanupData, mid string, offset int) (any, error) {
	latest := map[string]cleanupReceipt{}
	for _, r := range d.Receipts {
		if r.State == "verified" && r.At > latest[r.UID].At {
			latest[r.UID] = r
		}
	}
	var rows []cleanupReceipt
	for _, r := range latest {
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(x, y cleanupReceipt) int {
		if x.At > y.At {
			return -1
		}
		if x.At < y.At {
			return 1
		}
		return strings.Compare(x.UID, y.UID)
	})
	if offset < 0 || offset > len(rows) {
		return nil, errCleanup
	}
	end := offset + min(50, len(rows)-offset)
	records := []map[string]string{}
	for _, r := range rows[offset:end] {
		records = append(records, map[string]string{"uid": r.UID, "name": r.Name})
	}
	return map[string]any{"account_mid": mid, "records": records, "has_more": end < len(rows)}, nil
}

func (l *Library) cleanupLogin(ctx context.Context, a account) (map[string]any, error) {
	if !l.CurrentLogin(a.MID, a.Revision) {
		return nil, errChanged
	}
	p, nav, e := l.profile(ctx, a.Cookie)
	if e != nil {
		return nil, e
	}
	if p.MID != a.MID {
		return nil, errChanged
	}
	return nav, nil
}
func (l *Library) cleanupRelation(ctx context.Context, a account, uid string, nav map[string]any) (string, bool, error) {
	if uid == a.MID || !positive.MatchString(uid) || len(uid) > 20 {
		return "", false, errCleanup
	}
	if !l.CurrentLogin(a.MID, a.Revision) {
		return "", false, errChanged
	}
	args := url.Values{"mid": {uid}}
	if e := biliplatform.SignSpace(args, nav, time.Now().Unix()); e != nil {
		return "", false, e
	}
	data, e := l.reader(a.Cookie)(ctx, biliplatform.CleanupRelationPath, args)
	if e != nil {
		return "", false, e
	}
	out := object(data["relation"])
	return biliplatform.CleanupRelation(data, a.MID, uid), str(out["mid"]) == uid && str(out["attribute"]) == "128", nil
}

func (l *Library) cleanupOwner(ctx context.Context, a account, work string) (string, error) {
	if !cleanupWork.MatchString(work) {
		return "", errCleanup
	}
	v, e := l.reader(a.Cookie)(ctx, "/x/web-interface/view", url.Values{"bvid": {work}})
	if e != nil {
		return "", e
	}
	aid := str(v["aid"])
	if str(v["bvid"]) != work || !positive.MatchString(aid) || str(object(v["owner"])["mid"]) != a.MID {
		return "", errCleanup
	}
	return aid, nil
}

func (l *Library) scanCleanup(ctx context.Context, a account, work string) (cleanupSnapshot, error) {
	var scan cleanupSnapshot
	if _, e := l.cleanupLogin(ctx, a); e != nil {
		return scan, e
	}
	aid, e := l.cleanupOwner(ctx, a, work)
	if e != nil {
		return scan, e
	}
	get := l.reader(a.Cookie)
	read := func(ctx context.Context, path string, params url.Values) (map[string]any, error) {
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		return get(ctx, path, params)
	}
	snap, e := collectComments(ctx, read, aid, true)
	if e != nil {
		return scan, e
	}
	if !l.CurrentLogin(a.MID, a.Revision) {
		return scan, errChanged
	}
	scan = cleanupSnapshot{AID: aid, Login: a.Revision, Snap: snap}
	return scan, nil
}

func cleanupIdentity(row map[string]any) string {
	c := object(row["content"])
	data, _ := json.Marshal([]any{id(row, "rpid"), id(row, "mid"), id(row, "parent"), id(row, "root"), str(c["message"]), c["image_sources"], c["invalid_image"]})
	return string(data)
}

func (s cleanupSnapshot) rows(work string) []cleanupRow {
	var result []cleanupRow
	for _, parent := range s.Snap.Roots {
		root := id(parent, "rpid")
		row := func(r map[string]any) cleanupRow {
			return cleanupRow{Work: work, AID: s.AID, Root: root, ID: id(r, "rpid"), UID: id(r, "mid"), Name: str(object(r["member"])["uname"]), Identity: cleanupIdentity(r)}
		}
		p := row(parent)
		for _, child := range s.Snap.Threads[root] {
			c := row(child)
			if p.Children == nil {
				p.Children = map[string]string{}
			}
			p.Children[c.ID] = c.Identity
			result = append(result, c)
		}
		result = append(result, p)
	}
	return result
}

func (l *Library) cleanupPage(ctx context.Context, a account, q cleanupInput) (any, error) {
	if !cleanupWork.MatchString(q.Work) || q.Page < 1 || q.Size <= 0 || (q.Action == "comments") != (q.Root == "") {
		return nil, errCleanup
	}
	scan, at, e := l.cleanupSource(ctx, a, q.Work, q.Page == 1 && q.Root == "")
	if e != nil {
		return nil, e
	}
	page, e := scan.Snap.Page(bilibili.Query{Root: q.Root, Page: q.Page, PageSize: q.Size, Sort: "time"}, nil)
	if e != nil {
		return nil, e
	}
	rows, _ := page["replies"].([]map[string]any)
	for _, r := range rows {
		r["cleanup_proof"] = l.cleanupProof(a, q.Work, at, r)
		c := object(r["content"])
		if c["image_sources"] != nil || c["invalid_image"] == true {
			c["message"] = str(c["message"]) + " [含图片]"
		}
		delete(c, "image_sources")
	}
	delete(page, "root")
	return page, nil
}
func (l *Library) cleanupSource(ctx context.Context, a account, work string, fresh bool) (cleanupSnapshot, int64, error) {
	var s cleanupSnapshot
	db, e := l.open(ctx)
	if e != nil {
		return s, 0, e
	}
	defer db.Close()
	if fresh {
		s, e = l.scanCleanup(ctx, a, work)
		if e != nil {
			return s, 0, e
		}
	}
	at, e := l.cache(ctx, db, a.MID, "cleanup-scan", work, &s, fresh)
	if e != nil {
		return s, 0, e
	}
	if at == 0 || s.Login != a.Revision {
		return s, 0, errCleanup
	}
	return s, at, nil
}
func (l *Library) cleanupProof(a account, work string, at int64, r map[string]any) string {
	return l.rowProof(a, cleanupRow{Work: work, Identity: cleanupIdentity(r)}, at)
}
func (l *Library) rowProof(a account, r cleanupRow, at int64) string {
	return l.ticket(a, fmt.Sprintf("cleanup/%s/%s/%s", r.Work, strconv.FormatInt(at, 10), r.Identity))
}

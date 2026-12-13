package bilidesktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}
func object(x any) map[string]any { v, _ := x.(map[string]any); return v }
func id(row map[string]any, name string) string {
	if s := str(row[name+"_str"]); s != "" {
		return s
	}
	return str(row[name])
}

var errClosed = errors.New("B 站已关闭评论区")
var errIncomplete = errors.New("列表不完整或已变化，请稍后刷新")

func (l *Library) rawRead(ctx context.Context, cookie, path string, params url.Values) ([]byte, error) {
	pause := filepath.Join(l.dir, "retry-at")
	if data, e := os.ReadFile(pause); e == nil {
		if until, e := time.Parse(time.RFC3339, string(data)); e == nil && time.Now().Before(until) {
			return nil, fmt.Errorf("平台暂缓请求，请在 %s 后重试", until.Local().Format("01-02 15:04:05"))
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.bilibili.com"+path+"?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("B 站请求无效")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Origin", "https://www.bilibili.com")
	req.Header.Set("Cookie", cookie)
	res, err := l.client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 B 站")
	}
	defer res.Body.Close()
	if res.StatusCode == 412 || res.StatusCode == 429 {
		return nil, l.throttle(res)
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("B 站 HTTP %d", res.StatusCode)
	}
	const limit = 8 << 20
	raw, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil || len(raw) > limit {
		return nil, errIncomplete
	}
	return raw, nil
}

func (l *Library) reader(cookie string) biliplatform.Get {
	return func(ctx context.Context, path string, params url.Values) (map[string]any, error) {
		raw, err := l.rawRead(ctx, cookie, path, params)
		if err != nil {
			return nil, err
		}
		var env struct {
			Code *int
			Data map[string]any
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&env) != nil || env.Code == nil {
			return nil, errIncomplete
		}
		switch *env.Code {
		case 0:
			if env.Data == nil {
				return nil, errIncomplete
			}
			return env.Data, nil
		case 12002, 12061:
			return nil, errClosed
		case 12006, 12022:
			return nil, fmt.Errorf("B 站返回 %d，%w", *env.Code, biliplatform.ErrMissing)
		case -101:
			return nil, errors.New("B 站登录已过期，请重新连接")
		default:
			return nil, fmt.Errorf("B 站返回 %d", *env.Code)
		}
	}
}

func (l *Library) throttle(res *http.Response) error {
	pause := filepath.Join(l.dir, "retry-at")
	now := time.Now()
	until := now.Add(2 * time.Minute)
	hint := res.Header.Get("Retry-After")
	if seconds, e := strconv.ParseUint(hint, 10, 32); e == nil {
		if t := now.Add(time.Duration(seconds) * time.Second); t.After(until) {
			until = t
		}
	} else if t, e := http.ParseTime(hint); e == nil && t.After(until) {
		until = t
	}
	if hostfile.WritePrivate(pause, []byte(until.Format(time.RFC3339))) != nil {
		return errStorage
	}
	return fmt.Errorf("B 站 HTTP %d，请在 %s 后重试", res.StatusCode, until.Format("01-02 15:04:05"))
}

func (l *Library) profile(ctx context.Context, cookie string) (account, map[string]any, error) {
	data, err := l.reader(cookie)(ctx, "/x/web-interface/nav", nil)
	if err != nil {
		return account{}, nil, err
	}
	mid := str(data["mid"])
	if data["isLogin"] != true || !positive.MatchString(mid) {
		return account{}, nil, errors.New("B 站登录状态无效，请重新连接")
	}
	return account{Cookie: cookie, MID: mid, Name: str(data["uname"])}, data, nil
}

type work struct {
	biliplatform.WorkItem
	AID      string `json:"aid"`
	Media    string `json:"media,omitempty"`
	HasCover bool   `json:"has_cover,omitempty"`
	source   string
}

func catalog(ctx context.Context, get biliplatform.Get, mid string, nav map[string]any) ([]work, error) {
	list := []work{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		v, err := biliplatform.Videos(ctx, get, mid, nav, page, 50, "")
		if err != nil {
			return nil, err
		}
		before := len(list)
		for _, item := range v.Items {
			aid := v.Known[item.ID].AID
			if !positive.MatchString(aid) || seen[item.ID] {
				return nil, errIncomplete
			}
			seen[item.ID] = true
			list = append(list, work{WorkItem: item, AID: aid, source: v.Known[item.ID].Cover})
		}
		if int64(page)*50 >= v.Count {
			if int64(len(list)) != v.Count {
				return nil, errIncomplete
			}
			return list, nil
		}
		if before == len(list) {
			return nil, errIncomplete
		}
	}
}

// Only keep fields used by the comment display and drafting workflow.
func comment(row map[string]any) map[string]any {
	mid := id(row, "mid")
	if mid == "" {
		mid = id(object(row["member"]), "mid")
	}
	original := object(row["content"])
	data := map[string]any{"message": str(original["message"])}
	sources, invalid := biliplatform.CommentImages(original)
	if len(sources) > 0 {
		data["image_sources"] = strings.Join(sources, "\n")
	}
	if invalid {
		data["invalid_image"] = true
	}
	return map[string]any{
		"mid":      mid,
		"rpid_str": id(row, "rpid"), "parent_str": id(row, "parent"), "root_str": id(row, "root"),
		"ctime": str(row["ctime"]), "like": str(row["like"]), "rcount": str(row["rcount"]), "action": str(row["action"]),
		"member":  map[string]any{"uname": str(object(row["member"])["uname"])},
		"content": data,
	}
}

func readComments(ctx context.Context, get biliplatform.Get, aid string) (bilibili.Snapshot, error) {
	return collectComments(ctx, get, aid, false)
}
func collectComments(ctx context.Context, get biliplatform.Get, aid string, strict bool) (bilibili.Snapshot, error) {
	snap := bilibili.Snapshot{Threads: map[string][]map[string]any{}}
	seen := map[string]bool{}
	const size = biliplatform.PageSize
	for page := 1; ; page++ {
		data, err := get(ctx, "/x/v2/reply", url.Values{"oid": {aid}, "type": {"1"}, "sort": {"2"}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(size)}})
		if errors.Is(err, errClosed) {
			return bilibili.Snapshot{Closed: true}, nil
		}
		if err != nil {
			return snap, err
		}
		count, err := strconv.Atoi(str(object(data["page"])["count"]))
		rows, ok := data["replies"].([]any)
		if err != nil || count < 0 || !ok && (count != 0 || data["replies"] != nil) {
			return snap, errIncomplete
		}
		before := len(seen)
		for _, raw := range rows {
			row := object(raw)
			root := id(row, "rpid")
			if !positive.MatchString(root) || seen[root] || str(row["oid"]) != aid || str(row["type"]) != "1" || id(row, "root") != "0" {
				return snap, errIncomplete
			}
			seen[root] = true
			children, e := strconv.Atoi(str(row["rcount"]))
			if e != nil || children < 0 {
				return snap, errIncomplete
			}
			if children > 0 {
				var replies []map[string]any
				var e error
				if strict {
					var live map[string]any
					live, replies, e = biliplatform.VerifiedThread(ctx, get, aid, root)
					if e == nil && id(comment(live), "mid") != id(comment(row), "mid") {
						return snap, errIncomplete
					}
				} else {
					_, replies, e = biliplatform.Thread(ctx, get, aid, "1", root)
				}
				if e != nil {
					return snap, e
				}
				if len(replies) != children {
					return snap, errIncomplete
				}
				for _, reply := range replies {
					snap.Threads[root] = append(snap.Threads[root], comment(reply))
				}
			}
			snap.Roots = append(snap.Roots, comment(row))
		}
		if page*size >= count {
			if len(seen) != count {
				return snap, errIncomplete
			}
			return snap, nil
		}
		if before == len(seen) {
			return snap, errIncomplete
		}
	}
}

func (l *Library) browse(ctx context.Context, a account, q query) (map[string]any, error) {
	db, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	works := []work{}
	checked, err := l.cache(ctx, db, a.MID, "works", "", &works, false)
	if err != nil {
		return nil, err
	}
	if q.Action == "works" {
		out := map[string]any{"account_mid": a.MID}
		if q.Cache == "sync" {
			var fresh []work
			e := l.refresh(ctx, a, func(get biliplatform.Get, nav map[string]any) error {
				var e error
				fresh, e = catalog(ctx, get, a.MID, nav)
				return e
			})
			if e == nil {
				if n := l.syncCovers(ctx, db, a.MID, fresh); n > 0 {
					out["sync_warning"] = fmt.Sprintf("%d 个封面更新失败，已保留可用的旧封面", n)
				}
				checked, err = l.cache(ctx, db, a.MID, "works", "", fresh, true)
				if err != nil {
					return nil, err
				}
				works = fresh
			} else {
				out["sync_warning"] = warning(checked, e)
				out["catalog_error"] = out["sync_warning"]
			}
		}
		for i := range works {
			works[i].Media = MediaPath + l.ticket(a, works[i].ID) + "/" + works[i].ID + "/"
		}
		out["items"], out["not_synced"], out["synced_at"] = works, checked == 0, checked
		return out, nil
	}
	for _, item := range works {
		if item.ID == q.Work {
			switch q.Action {
			case "note":
				return l.note(ctx, db, a.MID, item.ID, q.Note)
			case "export-comments":
				var snap bilibili.Snapshot
				at, err := l.cache(ctx, db, a.MID, "comments", item.ID, &snap, false)
				if err != nil {
					return nil, err
				}
				snap.Checked = at
				if err := l.applyLikes(a.MID, item.ID, &snap); err != nil {
					return nil, err
				}
				file, err := snap.Export(item.ID)
				if err != nil {
					return nil, errors.New("没有可导出的评论快照，请刷新评论")
				}
				return map[string]any{"file": file}, nil
			}
			view := bilibili.Query{Root: q.Root, Sort: q.Sort, Page: q.Page, PageSize: q.Size}
			if view.Validate() != nil || (q.Action == "thread") != (q.Root != "") {
				return nil, errors.New("请选择有效的评论页")
			}
			return l.comments(ctx, db, a, item, view, q.Cache == "sync")
		}
	}
	return nil, errors.New("请先刷新本人作品并选择作品")
}

type ownerNote struct {
	Text    string `json:"text"`
	Version string `json:"version"`
}

func (l *Library) note(ctx context.Context, db *sql.DB, mid, id string, save *ownerNote) (map[string]any, error) {
	var existing ownerNote
	if _, err := l.cache(ctx, db, mid, "note", id, &existing, false); err != nil {
		return nil, err
	}
	if save != nil {
		if existing.Version != save.Version {
			return nil, errors.New("另一窗口已更新备注，请复制当前修改，重新打开工作台后再编辑")
		}
		if strings.ContainsRune(save.Text, 0) || utf8.RuneCountInString(save.Text) > 4000 {
			return nil, errors.New("备注含无效字符或超过 4000 字")
		}
		existing = ownerNote{Text: save.Text, Version: rand.Text()}
		if _, err := l.cache(ctx, db, mid, "note", id, &existing, true); err != nil {
			return nil, err
		}
	}
	return map[string]any{"note": existing.Text, "version": existing.Version}, nil
}

func (l *Library) refresh(ctx context.Context, a account, fetch func(biliplatform.Get, map[string]any) error) error {
	profile, nav, err := l.profile(ctx, a.Cookie)
	if err != nil {
		return err
	}
	if profile.MID != a.MID {
		return errChanged
	}
	return fetch(l.reader(a.Cookie), nav)
}

func warning(at int64, e error) string {
	if at == 0 {
		return e.Error() + "，尚无本机快照"
	}
	return e.Error() + "，已保留上次同步的数据"
}

func (l *Library) comments(ctx context.Context, db *sql.DB, a account, item work, view bilibili.Query, sync bool) (map[string]any, error) {
	var snap bilibili.Snapshot
	checked, err := l.cache(ctx, db, a.MID, "comments", item.ID, &snap, false)
	if err != nil {
		return nil, err
	}
	var notice string
	pictureWarning := false
	if sync {
		var fresh bilibili.Snapshot
		e := l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
			var e error
			fresh, e = readComments(ctx, get, item.AID)
			return e
		})
		if e != nil {
			notice = warning(checked, e)
		} else {
			if n := l.syncPictures(ctx, db, a, item.ID, fresh); n > 0 {
				pictureWarning = true
				notice = fmt.Sprintf("%d 张图片未能同步，相关评论需手动核对", n)
			}
			checked, err = l.cache(ctx, db, a.MID, "comments", item.ID, fresh, true)
			if err != nil {
				return nil, err
			}
			snap = fresh
		}
	}
	snap.Checked = checked
	if err := l.applyLikes(a.MID, item.ID, &snap); err != nil {
		return nil, err
	}
	page, err := snap.Page(view, nil)
	if err == nil {
		l.pictureURLs(a, item.ID, checked, page)
	}
	if err != nil {
		return nil, err
	}
	if notice != "" {
		page["sync_warning"] = notice
		page["picture_warning"] = pictureWarning
	}
	return page, nil
}

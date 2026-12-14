// Package bilidesktop owns the standalone application's local account and
// browsing cache. Opening a page never needs a workstation or a network call.
package bilidesktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workbench/browsecache"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

func (l *Library) applyLikes(mid, work string, snap *bilibili.Snapshot) error {
	if l.ApplyLikes == nil {
		return nil
	}
	return l.ApplyLikes(mid, work, snap)
}

type Library struct {
	base         string
	ApplyLikes   func(string, string, *bilibili.Snapshot) error
	dir          string
	client       *http.Client
	binding      string
	qr           *biliplatform.QRLogin
	beforeChange func() error
}

type account struct {
	Cookie   string
	MID      string
	Name     string
	Revision string
}

type query struct {
	Action      string     `json:"action"`
	DynamicID   string     `json:"dynamic_id"`
	Cursor      string     `json:"cursor"`
	CatalogStep string     `json:"catalog_step"`
	Revision    string     `json:"revision"`
	Cookie      string     `json:"cookie"`
	LoginID     string     `json:"login_id"`
	MID         string     `json:"account_mid"`
	Cache       string     `json:"cache_mode"`
	Kind        string     `json:"kind"`
	Work        string     `json:"bvid"`
	Root        string     `json:"root"`
	Page        int        `json:"page"`
	Size        int        `json:"page_size"`
	Sort        string     `json:"sort"`
	Note        *ownerNote `json:"note"`
}

var errChanged = errors.New("账号已变化，请刷新工作台后重试")
var errStorage = errors.New("无法读写本机 B 站数据，请检查当前用户和应用目录")
var positive = regexp.MustCompile("^[1-9][0-9]*$")

func New(base string, beforeChange func() error) *Library {
	return &Library{base: base,
		dir:     filepath.Join(base, "AgentHome", "Workbenches", "bilibili", "Library"),
		binding: rand.Text(), beforeChange: beforeChange,
		client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (l *Library) Close() { l.client.CloseIdleConnections() }

func (l *Library) session() (account, error) {
	var a account
	d, err := workspacefs.EnsurePath(l.dir)
	if err != nil {
		return a, errStorage
	}
	defer d.Close()
	const name = "account.bin"
	st, err := d.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return a, errStorage
	}
	enc, err := d.ReadFile(name)
	if err != nil {
		return a, errStorage
	}
	raw, err := workbenchlink.Protect(filepath.Join(l.dir, name), enc, false)
	if err != nil || json.Unmarshal(raw, &a) != nil || a.Revision == "" || (a.Cookie != "" && !positive.MatchString(a.MID)) {
		return account{}, errStorage
	}
	return a, nil
}

func (l *Library) Active() (string, error) {
	a, err := l.session()
	return a.MID, err
}

func (a account) public() map[string]any {
	return map[string]any{"logged_in": a.MID != "", "name": a.Name, "mid": a.MID, "revision": a.Revision}
}

func (l *Library) replace(a account) (any, error) {
	release, err := hostfile.TryLock(filepath.Join(l.dir, "publication.lock"))
	if err != nil {
		return nil, errors.New("正在处理投稿或发布授权，请稍后再切换账号")
	}
	defer release()
	a.Revision = rand.Text()
	raw, _ := json.Marshal(a)
	path := filepath.Join(l.dir, "account.bin")
	enc, err := workbenchlink.Protect(path, raw, true)
	if err != nil {
		return nil, errStorage
	}
	if err := l.beforeChange(); err != nil {
		return nil, err
	}
	if hostfile.WritePrivate(path, enc) != nil {
		return nil, errStorage
	}
	l.qr = nil
	return a.public(), nil
}

func (l *Library) open(ctx context.Context) (*sql.DB, error) {
	path := filepath.Join(l.dir, "browse.sqlite")
	for _, suffix := range []string{"", "-journal", "-shm", "-wal"} {
		if st, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) && (err != nil || !st.Mode().IsRegular()) {
			return nil, errStorage
		}
	}
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, errStorage
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, browsecache.Schema); err != nil {
		db.Close()
		return nil, errStorage
	}
	return db, nil
}

// Sealed payloads and a per-account scope keep the cache local. No
// authentication material is written to the SQLite database.
func (l *Library) cache(ctx context.Context, db *sql.DB, mid, kind, work string, v any, save bool) (int64, error) {
	path := filepath.Join(l.dir, "browse.sqlite") + "\x00" + mid + "\x00" + kind + "\x00" + work
	if save {
		b, err := json.Marshal(v)
		if err != nil {
			return 0, errStorage
		}
		enc, err := workbenchlink.Protect(path, b, true)
		at := time.Now().UnixMilli()
		if err != nil || browsecache.Write(ctx, db, mid, kind, work, "", enc, at) != nil {
			return 0, errStorage
		}
		return at, nil
	}
	var enc []byte
	at, err := browsecache.Read(ctx, db, mid, kind, work, "", &enc)
	if err != nil {
		return 0, errStorage
	}
	if at == 0 {
		return 0, nil
	}
	b, err := workbenchlink.Protect(path, enc, false)
	if err != nil || json.Unmarshal(b, v) != nil {
		return 0, errStorage
	}
	return at, nil
}

func (l *Library) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q query
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "请求格式无效", 400)
		return
	}
	out, err := l.execute(r.Context(), q)
	if err != nil {
		status := 400
		if errors.Is(err, errChanged) {
			status = 409
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (l *Library) execute(ctx context.Context, q query) (any, error) {
	dir, err := workspacefs.EnsurePath(l.dir)
	if err != nil {
		return nil, errStorage
	}
	defer dir.Close()
	// One executor per installation for login and platform reads. Other
	// windows may still browse their last complete snapshots during refresh.
	if q.CatalogStep != "" && (q.Action != "works" || q.Kind != "video" || q.Cache != "sync") {
		return nil, errChanged
	}
	if q.Action != "status" && q.Cache != "local" || q.Cache == "sync" || q.Note != nil {
		release, err := hostfile.TryLock(filepath.Join(l.dir, "sync.lock"))
		if err != nil {
			return nil, errors.New("另一窗口正在同步或登录，请稍后重试")
		}
		defer release()
	}
	a, err := l.session()
	if err != nil {
		return nil, err
	}
	if q.Action == "status" && q.Cache != "sync" {
		return a.public(), nil
	}
	if q.Revision != a.Revision {
		return nil, errChanged
	}
	login := func(cookie string) (any, error) {
		cookie = strings.TrimSpace(cookie)
		req := http.Request{Header: http.Header{"Cookie": []string{cookie}}}
		for _, name := range []string{"SESSDATA", "bili_jct"} {
			v, e := req.Cookie(name)
			if len(cookie) > 16000 || strings.ContainsAny(cookie, "\r\n") || e != nil || v.Value == "" {
				return nil, errors.New("请使用有效的 B 站登录凭据")
			}
		}
		next, _, e := l.profile(ctx, cookie)
		if e != nil {
			return nil, e
		}
		return l.replace(next)
	}
	switch q.Action {
	case "note", "export-comments":
		if q.Cache != "local" {
			return nil, errors.New("请从本机作品读取")
		}
		fallthrough
	case "works", "comments", "thread", "detail":
		if a.MID == "" || a.MID != q.MID || q.Kind != "video" && q.Kind != "dynamic" || q.Cache != "local" && q.Cache != "sync" {
			return nil, errChanged
		}
		if q.Kind == "video" && (q.Action == "detail" || q.DynamicID != "" || q.Cursor != "") {
			return nil, errChanged
		}
		out, e := l.browse(ctx, a, q)
		if current, err := l.session(); err != nil || current.Revision != a.Revision {
			return nil, errChanged
		}
		return out, e
	}
	if q.Cache == "local" {
		return nil, errors.New("本地浏览不能更改账号")
	}
	switch q.Action {
	case "status":
		if a.MID == "" {
			return a.public(), nil
		}
		next, _, e := l.profile(ctx, a.Cookie)
		if e != nil {
			return nil, e
		}
		if next.MID != a.MID {
			return nil, errChanged
		}
		next.Revision = a.Revision
		return next.public(), nil
	case "login":
		return login(q.Cookie)
	case "logout":
		return l.replace(account{})
	case "login_begin", "login_poll", "login_cancel":
		value, e := biliplatform.Login(ctx, l.client, &l.qr, q.Action, q.LoginID, l.binding+a.Revision, login)
		if e == nil && q.Action == "login_begin" {
			value.(map[string]any)["qr_image"] = base64.StdEncoding.EncodeToString(l.qr.PNG)
		}
		return value, e
	}
	return nil, errors.New("独立工作台未开放该操作")
}

package bilidesktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

func str(v any) string                          { return biliplatform.String(v) }
func object(x any) map[string]any               { v, _ := x.(map[string]any); return v }
func id(row map[string]any, name string) string { return biliplatform.ID(row, name) }

var errClosed = biliplatform.ErrClosed
var errIncomplete = biliplatform.ErrIncompleteList

func (l *Library) rawRead(ctx context.Context, cookie, path string, params url.Values) ([]byte, error) {
	pause := filepath.Join(l.dir, "retry-at")
	if data, e := os.ReadFile(pause); e == nil {
		if until, e := time.Parse(time.RFC3339, string(data)); e == nil && time.Now().Before(until) {
			return nil, fmt.Errorf("平台暂缓请求，请在 %s 后重试", until.Local().Format("01-02 15:04:05"))
		}
	}
	req, err := biliplatform.NewRequest(ctx, path, params, cookie, false)
	if err != nil {
		return nil, err
	}
	raw, err := biliplatform.Raw(l.client, req)
	if limit := biliplatform.RateLimit(err); limit != nil {
		return nil, l.throttle(limit)
	}
	if errors.Is(err, biliplatform.ErrIncomplete) {
		return nil, errIncomplete
	}
	return raw, err
}

func (l *Library) reader(cookie string) biliplatform.Get {
	return func(ctx context.Context, path string, params url.Values) (map[string]any, error) {
		raw, err := l.rawRead(ctx, cookie, path, params)
		if err != nil {
			return nil, err
		}
		data, err := biliplatform.Decode(raw)
		if err == nil && data != nil {
			return data, nil
		}
		var response *biliplatform.ResponseError
		if !errors.As(err, &response) {
			return nil, errIncomplete
		}
		switch {
		case biliplatform.CommentsClosed(err):
			return nil, errClosed
		case biliplatform.TargetMissing(err):
			return nil, fmt.Errorf("B 站返回 %d，%w", response.Code, biliplatform.ErrMissing)
		case response.Code == -101:
			return nil, errors.New("B 站登录已过期，请重新连接")
		default:
			return nil, fmt.Errorf("B 站返回 %d", response.Code)
		}
	}
}

func (l *Library) throttle(res *biliplatform.ResponseError) error {
	pause := filepath.Join(l.dir, "retry-at")
	now := time.Now()
	until := biliplatform.RetryUntil(now, now.Add(2*time.Minute), res.RetryAfter)
	if hostfile.WritePrivate(pause, []byte(until.Format(time.RFC3339))) != nil {
		return errStorage
	}
	return fmt.Errorf("B 站 HTTP %d，请在 %s 后重试", res.HTTPStatus, until.Format("01-02 15:04:05"))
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

// Only keep fields used by the comment display and drafting workflow.
func comment(row map[string]any) map[string]any {
	mid := bilibili.Author(row)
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
	return readArea(ctx, get, aid, "1")
}
func readArea(ctx context.Context, get biliplatform.Get, aid, kind string) (bilibili.Snapshot, error) {
	threads, err := biliplatform.ReadCommentArea(ctx, get, aid, kind)
	if errors.Is(err, errClosed) {
		return bilibili.Snapshot{Closed: true}, nil
	}
	if err != nil {
		return bilibili.Snapshot{}, err
	}
	snap := bilibili.Snapshot{Threads: map[string][]map[string]any{}}
	for _, thread := range threads {
		root := id(thread.Root, "rpid")
		snap.Roots = append(snap.Roots, comment(thread.Root))
		for _, reply := range thread.Children {
			snap.Threads[root] = append(snap.Threads[root], comment(reply))
		}
	}
	return snap, nil
}

func (l *Library) browse(ctx context.Context, a account, q query) (map[string]any, error) {
	db, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if q.Kind == "dynamic" {
		return l.browseDynamics(ctx, db, a, q)
	}
	works := []work{}
	checked, err := l.cache(ctx, db, a.MID, "works", "", &works, false)
	if err != nil {
		return nil, err
	}
	if q.Action == "works" {
		out := map[string]any{"account_mid": a.MID}
		if q.Cache == "sync" {
			step, err := l.refreshCatalog(ctx, db, a, checked, q.CatalogStep)
			if err != nil {
				out["sync_warning"] = warning(checked, err)
				out["catalog_error"] = out["sync_warning"]
			} else if step.Cursor != "" {
				out["catalog_progress"] = step.progress()
				return out, nil
			} else {
				checked, works = step.Base, step.Works
				if step.Failed > 0 {
					out["sync_warning"] = fmt.Sprintf("%d 个封面更新失败，已保留可用的旧封面", step.Failed)
				}
			}
		}
		if q.Cache == "local" || out["catalog_error"] != nil {
			if s, e := l.pendingCatalog(ctx, db, a, checked); e == nil && s.Cursor != "" {
				out["catalog_progress"] = s.progress()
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
				var cached commentCache
				at, err := l.cache(ctx, db, a.MID, "comments", item.ID, &cached, false)
				snap := cached.Snapshot
				if err != nil {
					return nil, err
				}
				snap.Checked = cached.syncedAt("", at)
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

// FullAt is the last whole-work refresh. The SQLite revision still advances
// for every change, invalidating stale image tickets and review decisions.
type commentCache struct {
	AreaID   string `json:",omitempty"`
	AreaType string `json:",omitempty"`
	bilibili.Snapshot
	FullAt   int64            `json:",omitempty"`
	ThreadAt map[string]int64 `json:",omitempty"`
}

func (c commentCache) syncedAt(root string, revision int64) int64 {
	if t := c.ThreadAt[root]; t > 0 {
		return t
	}
	if c.FullAt > 0 {
		return c.FullAt
	}
	return revision
}

func (c commentCache) readThread(ctx context.Context, get biliplatform.Get, aid, kind, root string) (bilibili.Snapshot, error) {
	var fresh bilibili.Snapshot
	if c.CommentRoot(root) != root {
		return fresh, errors.New("本机没有这个楼层，请先刷新评论")
	}
	parent, children, err := biliplatform.Thread(ctx, get, aid, kind, root)
	if err != nil {
		return fresh, err
	}
	other := map[string]bool{}
	for _, r := range c.Roots {
		rid := id(r, "rpid")
		if rid == root {
			if bilibili.Author(parent) != bilibili.Author(r) {
				return fresh, errIncomplete
			}
			continue
		}
		other[rid] = true
		for _, child := range c.Threads[rid] {
			other[id(child, "rpid")] = true
		}
	}
	parent = comment(parent)
	parent["rcount"] = fmt.Sprint(len(children))
	fresh.Roots = []map[string]any{parent}
	fresh.Threads = map[string][]map[string]any{}
	for _, child := range children {
		if other[id(child, "rpid")] {
			return bilibili.Snapshot{}, errIncomplete
		}
		fresh.Threads[root] = append(fresh.Threads[root], comment(child))
	}
	return fresh, nil
}

func (c *commentCache) merge(root string, fresh bilibili.Snapshot, previous int64) {
	if root == "" {
		*c = commentCache{Snapshot: fresh}
		return
	}
	if c.FullAt == 0 {
		c.FullAt = previous
	}
	if c.ThreadAt == nil {
		c.ThreadAt = map[string]int64{}
	}
	c.ThreadAt[root] = time.Now().UnixMilli()
	for i, r := range c.Roots {
		if id(r, "rpid") == root {
			c.Roots[i] = fresh.Roots[0]
			break
		}
	}
	if c.Threads == nil {
		c.Threads = map[string][]map[string]any{}
	}
	c.Threads[root] = fresh.Threads[root]
}

func (l *Library) comments(ctx context.Context, db *sql.DB, a account, item work, view bilibili.Query, sync bool) (map[string]any, error) {
	var cached commentCache
	checked, err := l.cache(ctx, db, a.MID, "comments", item.ID, &cached, false)
	if err != nil {
		return nil, err
	}
	var notice string
	pictureWarning := false
	if sync {
		var fresh bilibili.Snapshot
		oid, kind := item.AID, "1"
		e := l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
			var e error
			if item.DynamicID != "" {
				post, err := biliplatform.OwnedDynamic(ctx, get, a.MID, item.DynamicID)
				if err != nil {
					return err
				}
				oid, kind = post.OID, post.Type
				if !positive.MatchString(oid) || !positive.MatchString(kind) {
					return errors.New("未取得该动态的评论区，请稍后再试")
				}
				if view.Root != "" && (cached.AreaID != oid || cached.AreaType != kind) {
					return errors.New("动态评论区已变化，请刷新全部评论")
				}
			}
			if view.Root != "" {
				fresh, e = cached.readThread(ctx, get, oid, kind, view.Root)
			} else {
				fresh, e = readArea(ctx, get, oid, kind)
			}
			return e
		})
		if e != nil {
			notice = warning(checked, e)
		} else {
			if n := l.syncPictures(ctx, db, a, item.ID, fresh); n > 0 {
				pictureWarning = true
				notice = fmt.Sprintf("%d 张图片未能同步，相关评论需手动核对", n)
			}
			cached.merge(view.Root, fresh, checked)
			if item.DynamicID != "" {
				cached.AreaID, cached.AreaType = oid, kind
			}
			checked, err = l.cache(ctx, db, a.MID, "comments", item.ID, cached, true)
			if err != nil {
				return nil, err
			}
		}
	}
	snap := cached.Snapshot
	snap.Checked = checked
	if err := l.applyLikes(a.MID, item.ID, &snap); err != nil {
		return nil, err
	}
	snap.Checked = cached.syncedAt(view.Root, checked)
	page, err := snap.Page(view, nil)
	if err == nil {
		if sync && view.Root != "" && (notice == "" || pictureWarning) {
			page["picture_revision"] = checked
			page["picture_links"] = l.renewPictures(a, item.ID, checked, snap, view.Root)
		}
		page["snapshot_revision"] = checked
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

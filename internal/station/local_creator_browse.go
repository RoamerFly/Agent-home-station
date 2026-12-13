package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/bilibili"
)

func readCreatorBrowse(ctx context.Context, db *sql.DB, scope, kind, work, page string, into any) (int64, error) {
	var checked int64
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT payload,checked FROM creator_browse WHERE scope=? AND kind=? AND work=? AND page=?",
		scope, kind, work, page).Scan(&raw, &checked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return checked, json.Unmarshal(raw, into)
}

func writeCreatorBrowse(ctx context.Context, db *sql.DB, scope, kind, work, page string, value any, observed int64) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO creator_browse(scope,kind,work,page,payload,checked) VALUES(?,?,?,?,?,?)
 ON CONFLICT(scope,kind,work,page) DO UPDATE SET payload=excluded.payload,checked=excluded.checked
 WHERE excluded.checked>=creator_browse.checked`, scope, kind, work, page, raw, observed)
	return err
}

type biliBrowseWork struct {
	biliWorkItem
	AID   string `json:"aid"`
	Cover string `json:"cover"`
}

type biliBrowseComments struct {
	Closed  bool
	Roots   []map[string]any
	Threads map[string][]map[string]any
}

func biliBrowseComment(row map[string]any) map[string]any {
	member, content := biliMap(row["member"]), biliMap(row["content"])
	return map[string]any{
		"rpid_str": biliCommentID(row, "rpid"), "parent_str": biliCommentID(row, "parent"), "root_str": biliCommentID(row, "root"),
		"ctime": biliString(row["ctime"]), "like": biliString(row["like"]), "action": biliString(row["action"]), "rcount": biliString(row["rcount"]),
		"member": map[string]any{"uname": biliString(member["uname"]), "avatar_url": biliCreatorAvatarPath(biliString(member["avatar"])),
			"level_info": map[string]any{"current_level": biliString(biliMap(member["level_info"])["current_level"])}},
		"content": map[string]any{"message": biliString(content["message"]), "image_urls": biliLocalCommentImageURLs(biliCommentImageURLs(content))},
	}
}

func (s *biliBrowseComments) add(root map[string]any, children []map[string]any) {
	s.Roots = append(s.Roots, biliBrowseComment(root))
	if len(children) == 0 {
		return
	}
	if s.Threads == nil {
		s.Threads = map[string][]map[string]any{}
	}
	id := biliCommentID(root, "rpid")
	for _, child := range children {
		s.Threads[id] = append(s.Threads[id], biliBrowseComment(child))
	}
}

func saveBiliBrowseComments(ctx context.Context, db *sql.DB, scope, work string, snapshot biliBrowseComments, observed int64, scanErr error) error {
	if biliCommentsClosed(scanErr) {
		snapshot = biliBrowseComments{Closed: true}
	} else if scanErr != nil {
		return scanErr
	}
	return writeCreatorBrowse(ctx, db, scope, "bili-comments", work, "", snapshot, observed)
}

func savedBiliMID(session biliSavedSession) string {
	if session.Cookie == "" {
		return ""
	}
	if biliInteger.MatchString(session.MID) {
		return session.MID
	}
	if mid := biliCookieValue(session.Cookie, "DedeUserID"); biliInteger.MatchString(mid) {
		return mid
	}
	return ""
}

func (b *biliWorkbench) localBrowseAccount(h *localHomeService) (creatorPlatformAccount, error) {
	owner, err := h.applicationOwner()
	if err != nil {
		return creatorPlatformAccount{}, err
	}
	if err := b.powerCheck(); err != nil {
		return creatorPlatformAccount{}, err
	}
	session := b.savedSession()
	mid := savedBiliMID(session)
	if mid == "" {
		return creatorPlatformAccount{}, errors.New("请先连接 B 站账号")
	}
	return creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: mid, Cookie: session.Cookie}, nil
}

func (b *biliWorkbench) browse(w http.ResponseWriter, r *http.Request, h *localHomeService, in biliWorkbenchInput) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	owner, err := h.applicationOwner()
	if err != nil {
		websession.Fail(w, 409, "请先准备本机主人身份")
		return
	}
	if in.CacheMode != "local" && in.CacheMode != "sync" || in.Kind != "video" ||
		in.Action != "works" && in.Action != "status" && in.Action != "comments" && in.Action != "thread" && in.Action != "export-comments" {
		websession.Fail(w, 400, "本机浏览请求无效")
		return
	}
	if err := b.powerCheck(); err != nil {
		if in.Action == "status" {
			websession.Respond(w, 200, map[string]bool{"logged_in": false, "paused": true})
		} else {
			websession.Fail(w, 409, err.Error())
		}
		return
	}
	saved := b.savedSession()
	mid := savedBiliMID(saved)
	if mid == "" {
		if in.Action == "status" {
			websession.Respond(w, 200, map[string]bool{"logged_in": false})
		} else {
			websession.Fail(w, 409, "请先连接 B 站账号")
		}
		return
	}
	if in.Action == "export-comments" && (in.CacheMode != "local" || in.AccountMID == "" || !validCreatorWorkID("bilibili", in.BVID)) {
		websession.Fail(w, 400, "导出需要当前账号和已同步的本机作品")
		return
	}
	if in.AccountMID != "" && mid != in.AccountMID {
		websession.Fail(w, 409, "B 站账号已变化")
		return
	}
	if in.Action == "comments" || in.Action == "thread" {
		if !validCreatorWorkID("bilibili", in.BVID) || in.Action == "thread" && !biliInteger.MatchString(in.Root) ||
			in.Page < 1 || in.PageSize < 1 || in.CacheMode == "sync" && (in.Page > 1_000_000 || in.PageSize > biliCommentPageSize) ||
			in.Sort != "" && in.Sort != "hot" && in.Sort != "time" {
			websession.Fail(w, 400, "作品、楼层或评论页码无效")
			return
		}
	}
	scope := localCheckpointKey("creator-automation-v1", owner.FishID, owner.ID, "bilibili", mid)
	db, err := openCreatorLedger(ctx, h.dataDir)
	if err != nil {
		websession.Fail(w, 503, "工作台数据库暂不可用")
		return
	}
	defer db.Close()
	var warning string
	if in.CacheMode == "sync" {
		syncCtx, stopSync := context.WithTimeout(ctx, 130*time.Second)
		if err := b.syncBrowse(syncCtx, h, db, scope, saved, mid, in); err != nil {
			warning = err.Error()
		}
		stopSync()
	}
	current, err := h.applicationOwner()
	if err != nil || current.ID != owner.ID || current.FishID != owner.FishID || b.savedSession() != saved || b.powerCheck() != nil {
		websession.Fail(w, 409, "B 站账号或授权已变化")
		return
	}
	if in.Action == "export-comments" {
		var works []biliBrowseWork
		checked, readErr := readCreatorBrowse(ctx, db, scope, "bili-works", "", "", &works)
		owned := false
		for _, item := range works {
			if item.BVID == in.BVID {
				owned = true
				break
			}
		}
		if readErr != nil || checked <= 0 || !owned {
			websession.Fail(w, 409, "请先同步当前账号的作品列表")
			return
		}
	}
	var out map[string]any
	switch in.Action {
	case "status":
		out = map[string]any{"logged_in": true, "mid": mid}
		_, err = readCreatorBrowse(ctx, db, scope, "bili-profile", "", "", &out)
	case "works":
		var works []biliBrowseWork
		var checked int64
		checked, err = readCreatorBrowse(ctx, db, scope, "bili-works", "", "", &works)
		if err == nil && checked > 0 {
			b.restoreBrowseCatalog(saved.Cookie, mid, works)
		}
		out = map[string]any{"items": works, "synced_at": checked, "not_synced": checked == 0}
	default:
		out, err = b.readBrowseComments(ctx, db, scope, mid, in)
	}
	if err != nil {
		websession.Fail(w, 503, "本机工作台数据暂不可读")
		return
	}
	if in.Action == "export-comments" {
		current, err := h.applicationOwner()
		if err != nil || current.ID != owner.ID || current.FishID != owner.FishID || b.savedSession() != saved || b.powerCheck() != nil {
			websession.Fail(w, 409, "B 站账号或授权已变化")
			return
		}
		if out["file"] == nil {
			websession.Fail(w, 409, "请先同步该作品的评论")
			return
		}
	}
	if warning != "" {
		out["sync_warning"] = warning
	}
	websession.Respond(w, 200, out)
}

func (b *biliWorkbench) syncBrowse(ctx context.Context, h *localHomeService, db *sql.DB, scope string, saved biliSavedSession, mid string, in biliWorkbenchInput) error {
	if !b.browseSync.TryLock() {
		return errors.New("另一项 B 站同步正在进行，当前显示上次保存的数据")
	}
	defer b.browseSync.Unlock()
	if in.Action == "comments" || in.Action == "thread" {
		if pause, active := b.platformBackoff(time.Now()); active {
			return pause
		}
	}
	if h.artifacts != nil && h.artifacts.chat != nil && h.artifacts.chat.creator != nil {
		gate := h.artifacts.chat.creator.lane("bilibili").operationGate()
		wait, stop := context.WithTimeout(ctx, 40*time.Second)
		defer stop()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-wait.Done():
			return errors.New("等待 B 站后台互动结束超时，当前显示本机数据")
		}
		stop()
	}
	start := time.Now().UnixMilli()
	nav, err := b.creatorAccount(ctx, saved.Cookie)
	if err != nil {
		return err
	}
	if biliString(nav["mid"]) != mid || b.savedSession() != saved {
		return errors.New("B 站账号已变化")
	}
	profile := map[string]any{"logged_in": true, "mid": mid, "name": biliString(nav["uname"]), "avatar": biliCreatorAvatarPath(biliString(nav["face"]))}
	if err := writeCreatorBrowse(ctx, db, scope, "bili-profile", "", "", profile, start); err != nil || in.Action == "status" {
		return err
	}
	if in.Action == "works" {
		works := []biliBrowseWork{}
		seen := map[string]bool{}
		for page := 1; ; page++ {
			result, err := b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: page, PageSize: 50}, saved.Cookie, mid, nav)
			if err != nil {
				return err
			}
			data := biliMap(result)
			items, _ := data["items"].([]biliWorkItem)
			prior := len(works)
			for _, item := range items {
				if !seen[item.BVID] {
					known := b.catalogWork(saved.Cookie, mid, item.BVID)
					works = append(works, biliBrowseWork{item, known.aid, known.cover})
					seen[item.BVID] = true
				}
			}
			if data["has_more"] != true {
				total, err := strconv.Atoi(biliString(data["total"]))
				if err != nil || total != len(works) {
					return errors.New("B 站作品列表数量已变化，本机保留上次完整列表")
				}
				return writeCreatorBrowse(ctx, db, scope, "bili-works", "", "", works, start)
			}
			if len(works) == prior {
				return errors.New("B 站作品列表分页未前进")
			}
		}
	}
	snapshot := biliBrowseComments{}
	if in.Action == "thread" {
		work, err := b.ownedContent(ctx, in, saved.Cookie, mid)
		if err != nil {
			return err
		}
		root, children, err := b.creatorThread(ctx, saved.Cookie, work, in.Root)
		if err != nil && !biliCommentsClosed(err) {
			return err
		}
		if root != nil {
			snapshot.add(root, children)
		}
		snapshot.Closed = biliCommentsClosed(err)
		return writeCreatorBrowse(ctx, db, scope, "bili-thread", in.BVID, in.Root, snapshot, start)
	}
	_, err = b.collectCreatorWork(ctx, saved.Cookie, mid, biliWorkItem{BVID: in.BVID}, nil, &snapshot)
	if b.savedSession() != saved {
		return errors.New("B 站账号已变化")
	}
	return saveBiliBrowseComments(ctx, db, scope, in.BVID, snapshot, start, err)
}

// Older workstations already kept observed comments in the execution ledger.
// Use that evidence until the first full browsing snapshot is available.
func readKnownBiliBrowseComments(ctx context.Context, db *sql.DB, scope, work string) (biliBrowseComments, error) {
	out := biliBrowseComments{Threads: map[string][]map[string]any{}}
	rows, err := db.QueryContext(ctx, `SELECT e.id,e.root,e.text,e.author,e.time,e.like_state,COALESCE(m.images,'')
 FROM event e LEFT JOIN bili_comment_media m ON m.scope=e.scope AND m.work=e.work AND m.id=e.id
 WHERE e.scope=? AND e.work=? AND e.id NOT LIKE 'dm:%' ORDER BY e.time,e.id`, scope, work)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, root, text, author, liked, encoded string
		var posted int64
		if err := rows.Scan(&id, &root, &text, &author, &posted, &liked, &encoded); err != nil {
			return out, err
		}
		if !biliInteger.MatchString(id) || !biliInteger.MatchString(root) {
			continue
		}
		content := map[string]any{"message": text}
		var images []string
		if json.Unmarshal([]byte(encoded), &images) == nil {
			content["image_urls"] = biliLocalCommentImageURLs(images)
		}
		row := map[string]any{"rpid_str": id, "ctime": strconv.FormatInt(posted, 10),
			"member": map[string]string{"uname": author}, "content": content}
		if liked == "accepted" {
			row["action"] = "1"
		}
		if id == root {
			out.Roots = append(out.Roots, row)
		} else {
			out.Threads[root] = append(out.Threads[root], row)
		}
	}
	for _, row := range out.Roots {
		row["rcount"] = len(out.Threads[biliCommentID(row, "rpid")])
	}
	return out, rows.Err()
}

func (b *biliWorkbench) readBrowseComments(ctx context.Context, db *sql.DB, scope, mid string, in biliWorkbenchInput) (map[string]any, error) {
	var snapshot biliBrowseComments
	checked, err := readCreatorBrowse(ctx, db, scope, "bili-comments", in.BVID, "", &snapshot)
	if err != nil {
		return nil, err
	}
	if checked == 0 && in.Action == "export-comments" {
		return nil, nil
	}
	if checked == 0 {
		snapshot, err = readKnownBiliBrowseComments(ctx, db, scope, in.BVID)
		if err != nil {
			return nil, err
		}
	}
	if in.Action == "thread" && !snapshot.Closed {
		var thread biliBrowseComments
		at, err := readCreatorBrowse(ctx, db, scope, "bili-thread", in.BVID, in.Root, &thread)
		if err != nil {
			return nil, err
		}
		if at > checked {
			snapshot, checked = thread, at
		}
	}
	view := bilibili.Snapshot{Checked: checked, Closed: snapshot.Closed, Roots: snapshot.Roots, Threads: snapshot.Threads}
	if !view.Closed {
		if err := loadBiliBrowseActions(ctx, db, scope, in.BVID, &view); err != nil {
			return nil, err
		}
	}
	if in.Action == "export-comments" {
		file, err := view.Export(in.BVID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"file": file}, nil
	}
	query := bilibili.Query{Page: in.Page, PageSize: in.PageSize, Sort: in.Sort}
	var recent []map[string]any
	if in.Action == "thread" {
		query.Root = in.Root
		if in.Page == 1 && !view.Closed && !view.Deleted[in.Root] {
			recent = b.recentBiliThreadReplies(ctx, mid, in.BVID, in.Root, time.Now())
		}
	}
	return view.Page(query, recent)
}

func loadBiliBrowseActions(ctx context.Context, db *sql.DB, scope, work string, view *bilibili.Snapshot) error {
	actions, err := db.QueryContext(ctx, `SELECT id,kind,state FROM bili_human_action WHERE scope=? AND work=? AND kind IN ('delete','like')
 UNION ALL SELECT id,'round-like',like_state FROM event WHERE scope=? AND work=? AND id NOT LIKE 'dm:%' AND like_state='accepted'
 UNION ALL SELECT id,'delete','accepted' FROM event WHERE scope=? AND work=? AND reply_state='unavailable'`,
		scope, work, scope, work, scope, work)
	if err != nil {
		return err
	}
	defer actions.Close()
	deleted, liked, unliked := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for actions.Next() {
		var id, kind, state string
		if err := actions.Scan(&id, &kind, &state); err != nil {
			return err
		}
		if kind == "delete" {
			deleted[id] = state == "accepted"
		} else if state == "manual_unliked" {
			unliked[id] = true
		} else if state == "accepted" {
			liked[id] = true
		}
	}
	if err := actions.Err(); err != nil {
		return err
	}
	view.Deleted, view.Liked, view.Unliked = deleted, liked, unliked
	return nil
}

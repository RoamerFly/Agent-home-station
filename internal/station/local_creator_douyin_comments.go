package station

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/creatorledger"
	"wechat-bot/internal/workbench/douyincoord"
)

type creatorDouyinCommentInput struct {
	CacheMode string `json:"cache_mode,omitempty"`
	Action    string `json:"action"`
	Work      string `json:"work_id"`
	Target    string `json:"comment_id"`
	Root      string `json:"root_id"`
	Cursor    string `json:"cursor"`
	Text      string `json:"text"`
	Review    bool   `json:"review,omitempty"`
}

func (c *creatorAutomation) douyinCommentRoutes(owner *websession.Store, mux *http.ServeMux) {
	home := c.chat.home
	if home.douyinWeb != nil {
		c.douyinHistoryRoutes(owner, mux)
		creatorInterestRoutes(owner, mux, home, "douyin", func(ctx context.Context) (creatorPlatformAccount, func() bool, func(int) (biliCreativeWorksPage, error), error) {
			owner, err := home.applicationOwner()
			if err != nil {
				return creatorPlatformAccount{}, nil, nil, err
			}
			catalog, account, current, err := home.douyinWeb.interestCatalog(ctx, owner.FishID, owner.ID)
			return account, current, func(limit int) (biliCreativeWorksPage, error) { return douyinCreativeWorks(catalog, 1, limit) }, err
		})
	}
	mux.HandleFunc("POST /api/local/apps/douyin/workbench/comments", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var in creatorDouyinCommentInput
		if !websession.Decode(w, r, &in) {
			return
		}
		if in.CacheMode != "" && (in.Action != "read" || in.CacheMode != "local" && in.CacheMode != "sync") ||
			!validLocalDouyinCommentID(in.Work) || in.Root != "" && !validLocalDouyinCommentID(in.Root) ||
			in.Cursor != "" && !validLocalDouyinCommentID(in.Cursor) || in.Action != "read" && !validLocalDouyinCommentID(in.Target) {
			websession.Fail(w, 400, "抖音作品或评论编号无效")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 85*time.Second)
		defer cancel()
		result, err := c.douyinCommentAction(ctx, in)
		if errors.Is(err, stationbrowser.ErrDouyinWebLoginRequired) {
			websession.Respond(w, http.StatusConflict, map[string]string{
				"code":  "douyin_video_login_required",
				"error": "抖音作品页需要登录或网页验证，请在抖音登录窗口完成后刷新评论。",
			})
			return
		}
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		websession.Respond(w, 200, result)
	}))
}

func (c *creatorAutomation) douyinCommentAction(ctx context.Context, in creatorDouyinCommentInput) (any, error) {
	h := c.chat.home
	m := h.douyinWeb
	if m == nil {
		return nil, errors.New("抖音工作台尚未就绪")
	}
	owner, err := h.applicationOwner()
	if err != nil {
		return nil, err
	}
	catalog, record, err := m.readWorksCatalogView(ctx, owner.FishID, owner.ID, true)
	if err != nil || !m.view(record).CommentsEnabled || !validDouyinNoticeAccount(catalog.AccountID) {
		return nil, errors.New("请先同步本人作品并授权读取抖音评论")
	}
	var work localDouyinCatalogWork
	for _, item := range catalog.Works {
		if item.ID == in.Work {
			work = item
			break
		}
	}
	if !work.publishedPublicly() || work.MediaType != "video" && (work.MediaType != "images" || in.Action != "read") {
		return nil, errors.New("当前作品尚未核实为本人公开发布的作品，或此操作暂不支持图文")
	}
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !m.worksCatalogStillAuthorized(owner.FishID, owner.ID, record, catalog.AccountID) {
			return errLocalDouyinNoticeGrant
		}
		return nil
	}
	profile := filepath.Join(filepath.Dir(douyinWorksCatalogPath(h, owner.FishID)), record.Profile)
	switch in.Action {
	case "read":
		var cache *sql.DB
		cacheScope := localCheckpointKey("douyin-comment-browser", owner.FishID, owner.ID, catalog.AccountID,
			douyinWorksCatalogGrant(record), record.ProfileEpoch, record.Revision)
		cachePage := in.Root + "/" + in.Cursor
		access := (&localDouyinWebObservation{home: h}).access(owner.FishID, owner.ID, record, localDouyinWebView{})
		shared, e := m.coord.Read(catalog.AccountID, work.ID)
		if e != nil {
			return nil, e
		}
		liked := func(likes *sql.DB, id string) bool {
			if v := shared[id]; v.Like != "" {
				return v.Like == "liked"
			}
			if likes == nil {
				return false
			}
			var state string
			_ = likes.QueryRowContext(ctx, `SELECT state FROM comment_likes WHERE owner=? AND profile=? AND grant=? AND account=? AND work_id=? AND comment_id=?`,
				owner.ID, access.connection.AccountID, douyinWorksCatalogGrant(record), catalog.AccountID, work.ID, id).Scan(&state)
			return state == "applied"
		}
		if in.CacheMode != "" {
			cache, err = openCreatorLedger(ctx, h.dataDir)
			if err != nil {
				return nil, errors.New("本机评论数据库暂不可用")
			}
			defer cache.Close()
		}
		cached := func() (map[string]any, error) {
			result := map[string]any{}
			at, err := readCreatorBrowse(ctx, cache, cacheScope, "douyin-comments", work.ID, cachePage, &result)
			if err != nil {
				return nil, err
			}
			if err := check(); err != nil {
				return nil, err
			}
			if items, ok := result["items"].([]any); ok && len(items) > 0 {
				likes, _ := openDouyinAutoCommentLikes(ctx, h, owner.FishID, false)
				if likes != nil {
					defer likes.Close()
				}
				for _, item := range items {
					row := biliMap(item)
					id := biliString(row["id"])
					row["liked"] = liked(likes, id)
					row["interaction"] = shared[id].View()
				}
			}
			result["synced_at"], result["not_synced"] = at, at == 0
			return result, nil
		}
		if in.CacheMode == "local" {
			return cached()
		}
		if m.readComments == nil {
			return nil, errors.New("抖音评论读取服务尚未就绪")
		}
		observed := time.Now().UnixMilli()
		readCtx, stopRead := context.WithTimeout(ctx, 78*time.Second)
		page, err := m.readComments(readCtx, profile, stationbrowser.DouyinCommentsRequest{VideoID: work.ID, Note: work.MediaType == "images", RootCommentID: in.Root, Cursor: in.Cursor, Limit: 20}, check)
		stopRead()
		if errors.Is(err, stationbrowser.ErrDouyinWebLoginRequired) {
			return nil, err
		}
		if work.MediaType == "images" && errors.Is(err, stationbrowser.ErrDouyinCommentsUnavailable) {
			return nil, errors.New("暂未从抖音图文页读取到可核实的评论，请刷新或查看原作品")
		}
		if err != nil {
			return nil, localDouyinWebReadError(err)
		}
		if err := check(); err != nil {
			return nil, err
		}
		type comment struct {
			ID          string `json:"id"`
			Author      string `json:"author"`
			Text        string `json:"text"`
			Time        string `json:"time"`
			HasReplies  bool   `json:"has_replies"`
			Liked       bool   `json:"liked"`
			Interaction any    `json:"interaction,omitempty"`
		}
		rows := make([]comment, 0, len(page.Comments))
		likes, _ := openDouyinAutoCommentLikes(ctx, h, owner.FishID, false)
		if likes != nil {
			defer likes.Close()
		}
		for _, item := range page.Comments {
			row := comment{ID: item.ID, Author: item.Author, Text: item.Text, Time: item.CreatedAt, HasReplies: item.HasReplies, Liked: liked(likes, item.ID), Interaction: shared[item.ID].View()}
			rows = append(rows, row)
		}
		result := map[string]any{"items": rows, "next_cursor": page.NextCursor, "complete": page.Complete}
		if cache != nil {
			if err := writeCreatorBrowse(ctx, cache, cacheScope, "douyin-comments", work.ID, cachePage, result, observed); err != nil {
				return nil, errors.New("本机评论暂时无法保存")
			}
			result["synced_at"] = observed
		}
		return result, nil
	case "like":
		input := localDouyinAutoCommentLikeInput{Action: "creator_manual", explicit: true, Revision: record.Revision, WorkID: work.ID, RootCommentID: in.Root, targetComment: in.Target, beforeWrite: check}
		state, err := c.douyinLikeTarget(ctx, owner.FishID, owner.ID, record, catalog.AccountID, input)
		return map[string]any{"state": state}, err
	case "draft", "reply":
		if !record.RepliesEnabled {
			return nil, errors.New("请先在抖音账号设置中开启评论回复许可")
		}
		return c.douyinSingleReply(ctx, in, work, catalog.AccountID)
	default:
		return nil, errors.New("抖音评论操作无效")
	}
}

func (c *creatorAutomation) douyinSingleReply(ctx context.Context, in creatorDouyinCommentInput, work localDouyinCatalogWork, account string) (any, error) {
	m := c.chat.home.douyinWeb
	a, err := c.account(ctx, "douyin")
	if err != nil {
		return nil, err
	}
	if !a.Douyin.RepliesEnabled {
		return nil, errLocalDouyinNoticeGrant
	}
	shared, e := m.coord.Read(account, work.ID)
	if e != nil {
		return nil, e
	}
	switch shared[in.Target].Reply {
	case "accepted":
		return nil, douyincoord.ErrDuplicate
	case "uncertain":
		return nil, douyincoord.ErrPending
	}
	scope := localDouyinExecutionScope(a.Fish, a.Owner, a.Douyin)
	db, err := openLocalDouyinExecutionDB(ctx, c.chat.home, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("请先在执行回合同步互动通知，再回复此评论")
	}
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT r.notice_id FROM rounds r
WHERE r.scope=? AND r.work_id=? AND (EXISTS(SELECT 1 FROM round_candidates c WHERE c.scope=r.scope AND c.notice_id=r.notice_id AND c.candidate_id=?)
OR EXISTS(SELECT 1 FROM round_detail_candidates c WHERE c.scope=r.scope AND c.notice_id=r.notice_id AND c.candidate_id=?))
ORDER BY r.sequence DESC`, scope, work.ID, in.Target, in.Target)
	if err != nil {
		db.Close()
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	db.Close()
	if err != nil {
		return nil, err
	}
	var evidence localDouyinExecutionNoticeEvidence
	var relationInput localDouyinRoundsInput
	for _, id := range ids {
		entry, found, err := m.readExecutionNotice(ctx, scope, id)
		if err != nil {
			return nil, err
		}
		if parsed, _, _, valid := creatorNoticeRelationInput(entry); found && valid && parsed.TargetID == in.Target && entry.creatorAccount == account {
			evidence, relationInput = entry, parsed
			break
		}
	}
	if evidence.round.NoticeID == "" {
		return nil, errors.New("未找到与此评论精确匹配的互动通知，请先同步评论")
	}
	guard := func(ctx context.Context) error { return c.douyinCheck(ctx, a) }
	if err := guard(ctx); err != nil {
		return nil, err
	}
	if in.Action == "draft" {
		_, candidates, source, _ := creatorNoticeRelationInput(evidence)
		set := c.creatorDouyinToolSet(a, guard)
		notice := localDouyinNoticeProof{record: a.Douyin, profile: a.Profile}
		relation, allowed, err := creatorDouyinRelation(ctx, set, m, a, scope, relationInput, notice, evidence, candidates, source)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, errors.New("此评论未核实为主评论或对本账号评论的直接回复")
		}
		ownerAccount, workContext, check, err := m.creatorWorkEvidence(ctx, a.Fish, a.Owner, work.ID)
		if err != nil {
			return nil, err
		}
		if ownerAccount.ID != account {
			return nil, errLocalDouyinNoticeGrant
		}
		if strings.TrimSpace(workContext.Recognition) == "" {
			return nil, errors.New("请先在作品详情识别视频内容，再生成 AI 草稿")
		}
		interpretCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		workContext, _ = c.chat.loadCreatorUnderstanding(interpretCtx, ownerAccount, workContext, true, check)
		cancel()
		if err := check(); err != nil {
			return nil, err
		}
		drafts, err := generateCreatorReplies(ctx, c.chat, ownerAccount, workContext, []creatorReplyTarget{douyinCreatorReplyTarget(in.Target, account, relation)}, true)
		if err != nil {
			return nil, err
		}
		if err := guard(ctx); err != nil {
			return nil, err
		}
		if in.Review && len(drafts) > 0 {
			ledger, err := openCreatorLedger(ctx, c.chat.home.dataDir)
			if err != nil {
				return nil, err
			}
			defer ledger.Close()
			result, err := ledger.ExecContext(ctx, "UPDATE event SET draft=? WHERE scope=? AND work=? AND root=? AND reply_state='review' AND operation=''",
				drafts[0].Text, a.Scope, work.ID, in.Target)
			if err != nil {
				return nil, err
			}
			if count, err := result.RowsAffected(); err != nil || count != 1 {
				return nil, errors.New("此评论已离开待审列表，请刷新")
			}
		}
		return map[string]any{"items": drafts}, nil
	}
	text := strings.TrimSpace(in.Text)
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 1000 || strings.ContainsRune(text, 0) {
		return nil, errors.New("请填写有效的评论回复正文")
	}
	gate := c.lane("douyin").operationGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	default:
		return nil, errors.New("抖音工作台正在处理评论，请稍后再发送")
	}
	if err := guard(ctx); err != nil {
		return nil, err
	}
	ledger, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		return nil, err
	}
	defer ledger.Close()
	now := time.Now()
	observed, _ := time.Parse(time.RFC3339Nano, evidence.round.ObservedAt)
	event := creatorComment{ID: evidence.round.NoticeID, Root: in.Target, Work: work.ID, Seen: observed.Unix(), CanLike: true, CanReply: true}
	if err := creatorledger.Collect(ctx, ledger, a.Scope, []creatorComment{event}, now); err != nil {
		return nil, err
	}
	if err := queueCreatorDouyinManualReply(ctx, ledger, a.Scope, work.ID, in.Target, text, now); err != nil {
		return nil, err
	}
	c.requestWake("douyin")
	return map[string]any{"state": "queued"}, nil
}

// This context is descriptive. The verified relationship and delivery
// permission are checked independently of mentions in the comment body.
func douyinCreatorReplyTarget(id, owner string, relation localDouyinRoundRelationResult) creatorReplyTarget {
	target := creatorReplyTarget{ID: id}
	isOwner := func(uid string) bool {
		if !validLocalDouyinCommentID(uid) {
			return false
		}
		hash := sha256.Sum256([]byte(uid))
		return hex.EncodeToString(hash[:]) == owner
	}
	appendRow := func(row stationbrowser.DouyinCommentRelation, limit int) {
		entry := creatorCommentExcerpt{ID: row.CID, Text: creatorEvidenceText(row.Text, limit),
			Author: creatorEvidenceText(row.AuthorName, 100), Owner: isOwner(row.AuthorUID)}
		for _, mention := range row.Mentions {
			if strings.Contains(entry.Text, "@"+mention.Name) || strings.Contains(entry.Text, "＠"+mention.Name) {
				entry.Mentions = append(entry.Mentions, creatorMention{Name: mention.Name, AccountOwner: isOwner(mention.UID)})
			}
		}
		target.Chain = append(target.Chain, entry)
	}
	if relation.targetRow.ReplyID != "0" {
		if relation.rootRow != nil {
			appendRow(*relation.rootRow, 1200)
		}
		if relation.parentRow != nil && (relation.rootRow == nil || relation.parentRow.CID != relation.rootRow.CID) {
			appendRow(*relation.parentRow, 1200)
		}
		target.Incomplete = relation.rootRow == nil ||
			relation.parentRow == nil && relation.targetRow.ReplyToReplyID != "0" && relation.targetRow.ReplyToReplyID != relation.targetRow.ReplyID ||
			relation.parentRow != nil && relation.parentRow.ReplyToReplyID != "0" && relation.parentRow.ReplyToReplyID != relation.targetRow.ReplyID
	}
	appendRow(relation.targetRow, 3500)
	return target
}

func queueCreatorDouyinManualReply(ctx context.Context, db *sql.DB, scope, work, target, draft string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, reply, operation, saved string
	var manual bool
	var replyAfter int64
	err = tx.QueryRowContext(ctx, `SELECT e.id,e.reply_state,e.operation,e.draft,r.manual,COALESCE(d.reply_after,0)
FROM event e JOIN round r ON r.id=e.round LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
WHERE e.scope=? AND e.work=? AND e.root=? AND e.can_reply
ORDER BY CASE WHEN e.reply_state IN ('accepted','uncertain') OR e.operation<>'' THEN 0 ELSE 1 END,e.seen,e.id LIMIT 1`, scope, work, target).
		Scan(&id, &reply, &operation, &saved, &manual, &replyAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("未找到可处理的抖音评论")
	}
	if err != nil {
		return err
	}
	if operation != "" || reply == "accepted" || reply == "uncertain" || reply == "skipped" {
		return errors.New("此评论已处理或已有发送作业，请查看执行回合")
	}
	if reply == "queued" && manual && replyAfter == 0 && saved == draft {
		return nil
	}
	round := localCheckpointKey("creator-manual-comment-v1", scope, work, id, now.UnixNano())
	_, err = tx.ExecContext(ctx, `INSERT INTO manual_action_delay(scope,work,id,like_after,reply_after)
SELECT e.scope,e.work,e.id,
CASE WHEN e.like_state='queued' THEN CASE WHEN r.manual THEN COALESCE(d.like_after,0) ELSE MAX(r.start,r.next) END ELSE 0 END,0
FROM event e JOIN round r ON r.id=e.round LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
WHERE e.scope=? AND e.work=? AND e.id=?
ON CONFLICT(scope,work,id) DO UPDATE SET like_after=excluded.like_after,reply_after=excluded.reply_after`, scope, work, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,?,?,?,1,'pending')", round, scope, work, now.Unix(), now.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE event SET round=?,reply_state='queued',draft=? WHERE scope=? AND work=? AND id=?", round, draft, scope, work, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round WHERE scope=? AND NOT EXISTS(SELECT 1 FROM event WHERE event.round=round.id)", scope); err != nil {
		return err
	}
	return tx.Commit()
}

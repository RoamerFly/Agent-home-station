package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/douyincoord"
)

const douyinHistoryPath = "/api/local/apps/douyin/workbench/history"

type douyinHistoryInput struct {
	Action   string `json:"action"`
	Revision uint64 `json:"revision"`
	Version  string `json:"version"`
	Confirm  bool   `json:"confirm"`
}

func (c *creatorAutomation) douyinHistoryRoutes(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("POST "+douyinHistoryPath, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var q douyinHistoryInput
		if !websession.Decode(w, r, &q) {
			return
		}
		if q.Action != "history" || q.Confirm != (q.Version != "") {
			websession.Fail(w, 400, "请先核对本机互动记录")
			return
		}
		out, e := c.douyinHistory(r.Context(), q)
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		websession.Respond(w, 200, out)
	}))
}

func (c *creatorAutomation) douyinHistory(ctx context.Context, q douyinHistoryInput) (douyincoord.Report, error) {
	var empty douyincoord.Report
	h := c.chat.home
	m := h.douyinWeb
	owner, e := h.applicationOwner()
	if e != nil {
		return empty, e
	}
	catalog, record, e := m.readWorksCatalogView(ctx, owner.FishID, owner.ID, true)
	if e != nil || !validDouyinNoticeAccount(catalog.AccountID) || record.Revision != q.Revision {
		return empty, errors.New("请刷新账号、授权读取评论并同步本人作品")
	}
	guard := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		allowed := m.view(record).CommentsEnabled
		m.mu.Unlock()
		if !allowed || !m.worksCatalogStillAuthorized(owner.FishID, owner.ID, record, catalog.AccountID) {
			return errLocalDouyinNoticeGrant
		}
		return nil
	}
	if e := guard(); e != nil {
		return empty, e
	}
	var a douyincoord.Archive
	db, e := openDouyinAutoCommentLikes(ctx, h, owner.FishID, false)
	if e == nil {
		e = readOldDouyinLikes(ctx, db, owner.ID, catalog.AccountID, &a)
		db.Close()
		if e != nil {
			return empty, douyincoord.ErrStorage
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return empty, douyincoord.ErrStorage
	}
	if e := c.oldDouyinReplies(ctx, owner.FishID, owner.ID, catalog.AccountID, record, &a); e != nil {
		return empty, douyincoord.ErrStorage
	}
	scope := localCheckpointKey("station-history", owner.FishID, owner.ID, record.Revision, record.ProfileEpoch)
	return m.coord.MergeArchive(ctx, catalog.AccountID, scope, a, q.Confirm, q.Version, guard)
}

func readOldDouyinLikes(ctx context.Context, db *sql.DB, owner, account string, a *douyincoord.Archive) error {
	// The grant and profile may have rotated. The database belongs to one
	// workspace and stores the owner and creator UID digest on every row.
	rows, e := db.QueryContext(ctx, `SELECT work_id,comment_id,state,submitted,code FROM comment_likes WHERE owner=? AND account=? AND (state='applied' OR submitted<>0)`, owner, account)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var work, id, state, code string
		var submitted int
		if e := rows.Scan(&work, &id, &state, &submitted, &code); e != nil {
			return e
		}
		switch {
		case state == "applied" && (code == "already_applied" || code == "applied" && submitted == 1):
			a.Add(work, id, douyincoord.State{Like: "liked"})
		case submitted == 1 && state == "unknown" && code != "platform_rejected":
			a.Add(work, id, douyincoord.State{Like: "uncertain"})
		default:
			a.Unverified++
		}
	}
	return rows.Err()
}

func (c *creatorAutomation) oldDouyinReplies(ctx context.Context, fish, owner, account string, record localDouyinWebRecord, a *douyincoord.Archive) error {
	host, actor, e := c.chat.interactionHost()
	if e != nil || actor.Account != fish || actor.Requester != owner {
		return douyincoord.ErrStorage
	}
	project, e := c.chat.projectTools.forFish(fish)
	if e != nil {
		return e
	}
	verified := map[string]bool{}
	for after := int64(0); ; {
		page, e := project.store.JobsForTool(ctx, "application/douyin", "interaction", after, 128)
		if e != nil {
			return e
		}
		for _, j := range page.Items {
			if j.Context.Account != fish || j.Context.Requester != owner || j.Context.Thread != actor.Thread || j.State == "cancelled" || j.State == "failed" || j.State == "pending" {
				continue
			}
			q, e := host.InspectStoredInteraction(ctx, actor, j)
			if e != nil {
				if !errors.Is(e, apphost.ErrInteractionConflict) && !errors.Is(e, apphost.ErrInteractionReceipt) {
					return e
				}
				a.Unverified++
				continue
			}
			if q.Draft.Kind != "reply_comment" {
				continue
			}
			var origin localDouyinNoticeReplyOrigin
			if json.Unmarshal(q.Draft.Origin, &origin) != nil || !validLocalDouyinNoticeReplyOrigin(origin, q.Draft) {
				a.Unverified++
				continue
			}
			if origin.CreatorAccount != account {
				continue
			}
			if addOldDouyinReply(a, j, q, origin) {
				verified[localCheckpointKey(j.ID, origin.NoticeID, origin.WorkID, origin.TargetID)] = true
			}
		}
		if !page.HasMore {
			break
		}
		after = page.Next
	}
	// The event id identifies a notification, not its target comment. Count
	// orphaned events, but never promote them into reply receipts.
	if !record.NoticeAgent || !validDouyinNoticeAccount(record.NoticeAccount) {
		return nil
	}
	db, e := openCreatorLedger(ctx, c.chat.home.dataDir)
	if e != nil {
		return e
	}
	defer db.Close()
	scope := localCheckpointKey("creator-automation-v1", fish, owner, "douyin", record.NoticeAccount)
	rows, e := db.QueryContext(ctx, `SELECT operation,id,work,root FROM event WHERE scope=? AND reply_state IN ('accepted','uncertain')`, scope)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var operation, id, work, target string
		if e := rows.Scan(&operation, &id, &work, &target); e != nil {
			return e
		}
		if !verified[localCheckpointKey(operation, id, work, target)] {
			a.Orphans++
		}
	}
	return rows.Err()
}

func addOldDouyinReply(a *douyincoord.Archive, j pluginhost.Job, q apphost.InteractionQuery, o localDouyinNoticeReplyOrigin) bool {
	key, ok := localDouyinNoticeReplyRequestKey(j.Context.Account, j.Context.Requester, o.CreatorAccount, o.NoticeID)
	checkpoint, e := (&localDouyinWebInteraction{}).checkpoint(q.Checkpoint, q.Reference)
	if !ok || j.Context.RequestKey != "interaction/"+key || e != nil || !checkpoint.Submitted || checkpoint.VideoID != o.WorkID {
		a.Unverified++
		return false
	}
	state := douyincoord.State{Reply: "uncertain"}
	if j.State == "completed" {
		if !validLocalDouyinCommentID(j.RemoteID) || j.RemoteID == o.TargetID {
			a.Unverified++
			return false
		}
		state.Reply, state.ReplyID = "accepted", j.RemoteID
	}
	a.Add(o.WorkID, o.TargetID, state)
	return true
}

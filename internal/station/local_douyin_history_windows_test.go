package station

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

func TestDouyinHistoryImportsVerifiedJobsAndLikes(t *testing.T) {
	f, m, tools, contentID := syntheticNoticeReplyToolFixture(t)
	ctx := t.Context()
	const work = "7391234567890123456"
	account := fmt.Sprintf("%x", sha256.Sum256([]byte("900")))
	h := f.handler.chat
	host, actor, e := h.interactionHost()
	if e != nil {
		t.Fatal(e)
	}
	project, e := h.projectTools.forFish(actor.Account)
	if e != nil {
		t.Fatal(e)
	}
	store := project.store
	record, _, e := m.noticeState(actor.Account)
	if e != nil {
		t.Fatal(e)
	}
	access := (&localDouyinWebObservation{home: m.home}).access(actor.Account, actor.Requester, record, m.view(record))
	catalog := stationbrowser.DouyinCreatorWorksPage{Account: account, PageKey: "catalog", CoverageKnown: true, Works: []stationbrowser.DouyinCreatorWork{{ID: work, Title: "fixture", Visibility: "公开", Video: true}}}
	if e := m.captureWorksCatalog(ctx, access, localCreatorWorksCursor{}, catalog, catalog.Works, len(catalog.Works)); e != nil {
		t.Fatal(e)
	}
	// Create the real immutable tasks, then seed their historical checkpoints
	// locally. No provider submission or live platform request is involved.
	for _, item := range []struct{ notice, id, remote string }{{"101", "300", "1112"}, {"102", "301", ""}} {
		result, e := callSyntheticNoticeReply(t, tools, item.notice, item.id, contentID, item.id == "301")
		if e != nil {
			t.Fatal(e)
		}
		job, e := store.Job(ctx, result["job_id"].(string))
		if e != nil {
			t.Fatal(e)
		}
		q, e := host.InspectStoredInteraction(ctx, actor, job)
		if e != nil {
			t.Fatal(e)
		}
		job, e = store.ClaimJobWithSubmission(ctx, job.ID, job.Revision, mustLocalDouyinJSON(q.Reference))
		if e != nil {
			t.Fatal(e)
		}
		checkpoint := localDouyinInteractionCheckpoint{Version: 1, TaskID: job.ID, Manifest: q.Reference.ManifestSHA256, VideoID: work, Submitted: true, RemoteID: item.remote}
		_, e = store.InitializeHostState(ctx, "application-douyin", job.ID, checkpoint.Manifest, map[string]json.RawMessage{"interaction": mustLocalDouyinJSON(checkpoint)})
		if e != nil {
			t.Fatal(e)
		}
		if item.remote != "" {
			job, e = store.AcknowledgeJob(ctx, job.ID, job.Revision, item.remote)
			if e != nil {
				t.Fatal(e)
			}
			q.Reference.RemoteID = item.remote
			_, e = store.CompleteJob(ctx, job.ID, job.Revision, nil, mustLocalDouyinJSON(apphost.InteractionReceipt{Reference: q.Reference, State: "applied", Code: "applied"}))
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	db, e := openDouyinAutoCommentLikes(ctx, m.home, actor.Account, true)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for i, row := range [][4]string{{account, "300", "applied", "applied"}, {account, "302", "unknown", "submitted"}, {account, "bad", "applied", "applied"}, {"other", "305", "applied", "applied"}} {
		if _, e := db.ExecContext(ctx, `INSERT INTO comment_likes VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, actor.Requester, "prior-profile", fmt.Sprint(i), row[0], work, row[1], "author", "digest", row[2], row[3], 1, "date"); e != nil {
			t.Fatal(e)
		}
	}
	ledger, e := openCreatorLedger(ctx, m.home.dataDir)
	if e != nil {
		t.Fatal(e)
	}
	scope := localCheckpointKey("creator-automation-v1", actor.Account, actor.Requester, "douyin", record.NoticeAccount)
	_, e = ledger.ExecContext(ctx, `INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,can_like,can_reply) VALUES(?,?,'909','303','not shared','not shared',1,1,'synthetic','skipped','accepted',0,1)`, scope, work)
	ledger.Close()
	if e != nil {
		t.Fatal(e)
	}
	m.interact = func(context.Context, string, stationbrowser.DouyinInteractionRequest, func() error) (stationbrowser.DouyinInteractionResult, error) {
		t.Fatal("import called provider")
		return stationbrowser.DouyinInteractionResult{}, nil
	}
	req := map[string]any{"revision": record.Revision, "action": "history"}
	preview := func() map[string]any {
		code, v := f.request("POST", douyinHistoryPath, req, true)
		if code != 200 {
			t.Fatal(code, v)
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), account) || strings.Contains(string(raw), "合成") || strings.Contains(string(raw), "not shared") {
			t.Fatal("private data leaked")
		}
		return v
	}
	p := preview()
	if p["changed"] != float64(3) || p["pending"] != float64(2) || p["unverified"] != float64(1) || p["orphans"] != float64(1) {
		t.Fatal(p)
	}
	if before, e := m.coord.Read(account, work); e != nil || len(before) != 0 {
		t.Fatal(e, before)
	}
	req["confirm"], req["version"] = true, p["version"]
	preview()
	records, e := m.coord.Read(account, work)
	if e != nil || len(records) != 3 || records["300"].ReplyID != "1112" || records["300"].Like != "liked" || records["301"].Reply != "uncertain" || records["302"].Like != "uncertain" {
		t.Fatal(e, records)
	}
	if code, _ := f.request("POST", douyinHistoryPath, req, true); code != 409 {
		t.Fatal("replayed confirmation", code)
	}
	req["confirm"], req["version"] = false, ""
	if got := preview(); got["changed"] != float64(0) || got["preserved"] != float64(3) {
		t.Fatal(got)
	}
	req["revision"] = record.Revision + 1
	if code, _ := f.request("POST", douyinHistoryPath, req, true); code != 409 {
		t.Fatal("stale session", code)
	}
}

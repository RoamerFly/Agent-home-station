package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/creatorledger"
)

// Use the fixture's chosen round and synthetic clock, bypassing the polling interval.
func (c *creatorAutomation) executeRound(t *testing.T, ctx context.Context, db *sql.DB, a creatorPlatformAccount, s creatorAutomationSettings, r creatorRound) {
	d := creatorledger.Driver{Advance: func(ctx context.Context, s creatorAutomationSettings, r creatorRound) creatorledger.Result {
		return c.advanceResult(ctx, db, a, s, r)
	}}
	if _, e := d.Execute(ctx, db, a.Scope, s, r); e != nil {
		t.Fatal(e)
	}
}

func TestCreatorBiliCommentCollectionUsesProviderPageSize(t *testing.T) {
	pages := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			pages++
			if q := r.URL.Query(); q.Get("ps") != "20" || q.Get("pn") != fmt.Sprint(pages) {
				t.Fatalf("invalid provider pagination %v", q)
			}
			var rows []string
			start, end := 1, 20
			if pages == 2 {
				start, end = 21, 21
			}
			for id := start; id <= end; id++ {
				rows = append(rows, fmt.Sprintf(`{"rpid":%d,"oid":42,"type":1,"rcount":0,"mid":998,"root":0,"content":{"message":"合成评论"}}`, id))
			}
			return `{"code":0,"data":{"page":{"count":21},"replies":[` + strings.Join(rows, ",") + `]}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	events, err := b.collectCreatorWork(t.Context(), b.cookie(), "123", biliWorkItem{BVID: "BV1GJ411x7h7"}, nil)
	if err != nil || pages != 2 || len(events) != 21 || events[20].ID != "21" {
		t.Fatalf("comment collection ended early: %d pages, %d comments, %v", pages, len(events), err)
	}
}

func TestCreatorBiliNewThirdPartyRepliesReceiveLikesOnly(t *testing.T) {
	const work = "BV1GJ411x7h7"
	f := localChatFixture(t)
	ctx := t.Context()
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-time.Minute).Unix()
	root := fmt.Sprintf(`{"rpid":100,"oid":42,"type":1,"root":0,"mid":900,"rcount":4,"ctime":%d,"content":{"message":"旧主评论"}}`, old)
	thread := fmt.Sprintf(`{"root":%s,"page":{"count":4},"replies":[
{"rpid":200,"oid":42,"type":1,"root":100,"parent":100,"mid":123,"content":{"message":"号主回复"}},
{"rpid":300,"oid":42,"type":1,"root":100,"parent":200,"mid":902,"action":1,"ctime":%d,"content":{"message":"已经点赞的追问"}},
{"rpid":400,"oid":42,"type":1,"root":100,"parent":300,"mid":903,"ctime":%d,"content":{"message":"两位观众之间的新回复"}},
{"rpid":401,"oid":42,"type":1,"root":100,"parent":100,"mid":904,"ctime":%d,"content":{"message":"旧楼中楼"}}]}`,
		root, now.Unix(), now.Unix(), old)
	liked := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			return `{"code":0,"data":{"page":{"count":1},"replies":[` + root + `]}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":` + thread + `}`
		case "/x/v2/reply/action":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Method != http.MethodPost || r.Form.Get("oid") != "42" || r.Form.Get("rpid") != "400" || r.Form.Get("action") != "1" {
				t.Fatalf("unexpected automatic like: %v", r.Form)
			}
			liked++
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	service := &creatorAutomation{chat: f.handler.chat}
	a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: "123", Scope: "fixture", Cookie: b.cookie()}
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, err := creatorledger.SaveSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]creatorReplyTarget{}
	events, err := b.collectCreatorWork(ctx, a.Cookie, a.ID, biliWorkItem{BVID: work}, targets)
	// A direct reply to the creator remains eligible for background automation
	// (checked below), but must not appear in the one-click draft candidates.
	if err != nil || len(events) != 4 || len(targets) != 0 {
		t.Fatalf("wrong comment or reply scope: %+v, targets=%v, err=%v", events, targets, err)
	}
	if err := creatorledger.Collect(ctx, db, a.Scope, events, now); err != nil {
		t.Fatal(err)
	}
	checkState := func(id, like, reply string) {
		t.Helper()
		var actualLike, actualReply string
		err := db.QueryRowContext(ctx, "SELECT like_state,reply_state FROM event WHERE scope=? AND work=? AND id=?", a.Scope, work, id).Scan(&actualLike, &actualReply)
		if err != nil || actualLike != like || actualReply != reply {
			t.Fatalf("event %s: like=%q reply=%q err=%v", id, actualLike, actualReply, err)
		}
	}
	checkState("100", "off", "accepted")
	checkState("300", "accepted", "queued")
	checkState("400", "queued", "off")
	checkState("401", "off", "off")
	round, err := creatorledger.Due(ctx, db, a.Scope, settings, now)
	if err != nil || round == nil {
		t.Fatalf("round not due: %+v %v", round, err)
	}
	for _, event := range round.Comments {
		if event.Like == "queued" {
			if err := service.performBili(ctx, db, a, *round, event, "like_state"); err != nil {
				t.Fatal(err)
			}
		}
	}
	checkState("400", "accepted", "off")
	if liked != 1 {
		t.Fatalf("platform received %d like operations, want 1", liked)
	}
}

func TestCreatorBiliScanSkipsClosedWorksAndKeepsCheckingLatest(t *testing.T) {
	f := localChatFixture(t)
	const closed = "BV1GJ411x7h7"
	const open = "BV1GJ411x7h8"
	openReads := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/space/wbi/arc/search":
			if r.URL.Query().Get("pn") == "1" {
				return `{"code":0,"data":{"page":{"count":7},"list":{"vlist":[{"mid":123,"aid":42,"bvid":"BV1GJ411x7h8"},{"mid":123,"aid":43,"bvid":"BV1GJ411x7h7"}]}}}`
			}
			return `{"code":0,"data":{"page":{"count":7},"list":{"vlist":[{"mid":123,"aid":43,"bvid":"BV1GJ411x7h7"}]}}}`
		case "/x/v2/reply":
			if r.URL.Query().Get("oid") == "43" {
				return `{"code":12061,"message":"UP主已关闭评论区"}`
			}
			openReads++
			return `{"code":0,"data":{"page":{"count":1},"replies":[{"rpid":100,"oid":42,"type":1,"mid":998,"rcount":0,"root":0,"content":{"message":"合成评论"}}]}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	c := &creatorAutomation{chat: f.handler.chat}
	ctx := t.Context()
	a, err := c.account(ctx, "bilibili")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	if _, err := creatorledger.SaveSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: true, Replies: true}, now); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.Collect(ctx, db, a.Scope, []creatorComment{{Work: closed, ID: "101", Time: now.Unix(), CanLike: true, CanReply: true, Like: "accepted"}}, now); err != nil {
		t.Fatal(err)
	}
	result, err := c.collect(ctx, db, a, "", true)
	if err != nil || len(result.Closed) == 0 || result.Closed[0] != closed || openReads != 1 {
		t.Fatalf("closed work stopped batch: skipped=%v reads=%d err=%v", result.Closed, openReads, err)
	}
	var like, reply string
	if err := db.QueryRowContext(ctx, "SELECT like_state,reply_state FROM event WHERE scope=? AND work=?", a.Scope, closed).Scan(&like, &reply); err != nil ||
		like != "accepted" || reply != "comments_closed" {
		t.Fatalf("closed work left queued or lost accepted receipt: %s %s %v", like, reply, err)
	}
	n, err := creatorledger.QueueManual(ctx, db, a.Scope, "", true, false, now, result.Closed...)
	if err != nil || n != 1 {
		t.Fatalf("closed work was queued or open work was lost: %d %v", n, err)
	}
	due, err := creatorledger.Due(ctx, db, a.Scope, creatorAutomationSettings{}, now)
	if err != nil || due == nil || len(due.Comments) != 1 || due.Comments[0].Work != open {
		t.Fatalf("unexpected round: %+v %v", due, err)
	}
	if _, err := c.collect(ctx, db, a, "", false); err != nil {
		t.Fatal(err)
	}
	if openReads != 2 {
		t.Fatalf("first scan: %d", openReads)
	}
	c = &creatorAutomation{chat: f.handler.chat}
	if _, err := c.collect(ctx, db, a, "", false); err != nil || openReads != 3 {
		t.Fatalf("newest work missing while scanning older page: reads=%d %v", openReads, err)
	}
}

func TestCreatorLedgerGroupsFirstArrivalAndKeepsActionEpochs(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 11, 30, 19, 1, 0, 0, time.FixedZone("Asia/Shanghai", 28800))
	s, err := creatorledger.SaveSettings(ctx, db, "a", creatorAutomationSettings{Likes: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	s.Replies = true
	s, err = creatorledger.SaveSettings(ctx, db, "a", s, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	one := creatorComment{Work: "work", ID: "101", Seen: now.Unix(), Time: now.Unix(), Text: "first", CanLike: true, CanReply: true}
	two := creatorComment{Work: "work", ID: "102", Seen: now.Add(29 * time.Minute).Unix(), Time: now.Add(20 * time.Minute).Unix(), Text: "second", CanLike: true, CanReply: true}
	three := creatorComment{Work: "work", ID: "103", Seen: now.Add(30 * time.Minute).Unix(), Time: now.Add(30 * time.Minute).Unix(), Text: "third", CanLike: true, CanReply: true}
	foreign := two
	foreign.Work = "other"
	if err := creatorledger.Collect(ctx, db, "a", []creatorComment{one, two, three, foreign}, now); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.Collect(ctx, db, "a", []creatorComment{one}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	due, err := creatorledger.Due(ctx, after, "a", s, now.Add(29*time.Minute))
	if err != nil || due == nil || due.Work != "work" || len(due.Comments) != 2 {
		t.Fatalf("existing comments were not available during the window: %v %v", due, err)
	}
	due, err = creatorledger.Due(ctx, after, "a", s, now.Add(30*time.Minute))
	if err != nil || due == nil || len(due.Comments) != 2 {
		t.Fatalf("expected two comments in recovered first round: %+v %v", due, err)
	}
	if due.Comments[0].Reply != "off" || due.Comments[0].Like != "queued" ||
		due.Comments[1].Reply != "queued" || due.Comments[0].Seen != now.Unix() {
		t.Fatalf("first receipt or independent action baseline changed: %+v", due.Comments)
	}
	if rounds, _, err := creatorledger.List(ctx, after, "other-account", now.Truncate(24*time.Hour), "", 200); err != nil || len(rounds) != 0 {
		t.Fatal("account leaked rounds")
	}
}

func TestCreatorLedgerSettlesExhaustedAndKeepsExistingReceipts(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db, err := openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	const scope, work = "account", "123456"
	s, err := creatorledger.SaveSettings(ctx, db, scope, creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	first := creatorComment{Work: work, ID: "1", Root: "11", Time: now.Unix(), CanLike: true, CanReply: true, Like: "accepted"}
	second := creatorComment{Work: work, ID: "2", Root: "12", Time: now.Unix(), CanLike: true, CanReply: true}
	if err := creatorledger.Collect(ctx, db, scope, []creatorComment{first, second}, now); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.SaveOutcome(ctx, db, scope, first, "operation", "submitted-job"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE round SET attempts=?,reason='synthetic timeout'", creatorledger.MaxAttempts); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	day, _ := time.ParseInLocation("2006-01-02", now.In(loc).Format("2006-01-02"), loc)
	rounds, _, err := creatorledger.List(ctx, db, scope, day, "", 200)
	if err != nil || len(rounds) != 1 || rounds[0].State != "completed" || !strings.Contains(rounds[0].Reason, "synthetic timeout") {
		t.Fatalf("exhausted round stayed active: %+v %v", rounds, err)
	}
	events := rounds[0].Comments
	if len(events) != 2 || events[0].Like != "accepted" || events[0].Reply != "uncertain" || events[0].Operation != "submitted-job" ||
		events[1].Like != "failed" || events[1].Reply != "failed" {
		t.Fatalf("receipts or safe retry state lost: %+v", events)
	}
	n, err := creatorledger.QueueManual(ctx, db, scope, work, true, true, now.Add(time.Second))
	if err != nil || n != 1 {
		t.Fatalf("expected only the clean failure to be retryable: %d %v", n, err)
	}
	due, err := creatorledger.Due(ctx, db, scope, s, now.Add(time.Second))
	if err != nil || due == nil || len(due.Comments) != 1 || due.Comments[0].ID != second.ID {
		t.Fatalf("unexpected retry: %+v %v", due, err)
	}
}

func TestCreatorDouyinDuplicateNoticeAndExplicitReply(t *testing.T) {
	ctx := t.Context()
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Truncate(time.Second)
	const scope, work, target = "account", "123456", "9527"
	settings, err := creatorledger.SaveSettings(ctx, db, scope, creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	event := creatorComment{Work: work, ID: "110", Root: target, Time: now.Unix(), CanLike: true, CanReply: true}
	duplicate := event
	duplicate.ID = "111"
	if err := creatorledger.Collect(ctx, db, scope, []creatorComment{event, duplicate}, now); err != nil {
		t.Fatal(err)
	}
	if err := queueCreatorDouyinManualReply(ctx, db, scope, work, target, "合成手写回复", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	before, err := creatorledger.Due(ctx, db, scope, settings, now.Add(time.Second))
	if err != nil || before == nil || !before.Manual || len(before.Comments) != 1 {
		t.Fatalf("notice deduplication or manual queue failed: %+v %v", before, err)
	}
	if err := queueCreatorDouyinManualReply(ctx, db, scope, work, target, "合成手写回复", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	settings.Likes, settings.Replies = false, false
	if _, err := creatorledger.SaveSettings(ctx, db, scope, settings, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	after, err := creatorledger.Due(ctx, db, scope, settings, now.Add(2*time.Second))
	if err != nil || after == nil || after.ID != before.ID || len(after.Comments) != 1 ||
		after.Comments[0].Like != "off" || after.Comments[0].Reply != "queued" || after.Comments[0].Draft != "合成手写回复" {
		t.Fatalf("disabling automatic settings changed explicit reply: %+v %v", after, err)
	}
}

func TestCreatorBiliRoundUsesOneModelAndSendsOnlyVerifiedParent(t *testing.T) {
	const scene = "合成视频场景：摊主伸手收钱"
	f := localChatFixture(t)
	ctx := t.Context()
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	modelCalls, interpretations, likes, replies, details := 0, 0, 0, 0, 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
			if strings.Contains(policy, "从创作者视角解读") {
				interpretations++
				return "合成创意解读", nil
			}
			modelCalls++
			if len(history) != 1 || strings.Count(history[0]["content"], "合成作品标题") != 1 ||
				!strings.Contains(history[0]["content"], "合成子评论") ||
				!strings.Contains(history[0]["content"], "合成号主上游回复") ||
				!strings.Contains(history[0]["content"], `"account_owner":true`) ||
				!strings.Contains(history[0]["content"], `"owner_note":"合成号主解释"`) ||
				!strings.Contains(policy, "号主人制作并发布") ||
				strings.Count(history[0]["content"], "合成作品简介") != 1 ||
				strings.Count(history[0]["content"], scene) != 1 ||
				!strings.Contains(policy, "先从视频的画面、台词和具体动作找对应人物或事物") ||
				!strings.Contains(policy, "追问号主上一句时沿评论链回答") ||
				strings.Count(history[0]["content"], "合成创意解读") != 1 {
				t.Fatalf("bad grouped model input %v", history)
			}
			return `[{"id":"400","text":"子评论回复"},{"id":"200","text":"主评论回复"}]`, nil
		}), nil
	}
	b := ownBiliFixture(t, func(req *http.Request) string {
		switch req.URL.Path {
		case "/x/web-interface/view":
			details++
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"cid":43,"owner":{"mid":123},"title":"合成作品标题","desc":"合成作品简介"}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":2},"root":{"rpid":200,"oid":42,"type":1,"root":0,"mid":999,"content":{"message":"合成主评论"}},"replies":[
{"rpid":300,"oid":42,"type":1,"root":200,"parent":200,"mid":123,"content":{"message":"合成号主上游回复"}},
{"rpid":400,"oid":42,"type":1,"root":200,"parent":300,"mid":888,"content":{"message":"合成子评论"}}]}}`
		case "/x/v2/reply/action":
			_ = req.ParseForm()
			if req.Form.Get("rpid") != "400" || req.Form.Get("action") != "1" {
				t.Fatalf("unexpected like target %v", req.Form)
			}
			likes++
			return `{"code":0,"data":{}}`
		case "/x/v2/reply/add":
			_ = req.ParseForm()
			if req.Form.Get("parent") != "400" || req.Form.Get("root") != "200" || req.Form.Get("message") != "子评论回复" {
				t.Fatalf("unexpected platform reply %v", req.Form)
			}
			replies++
			return `{"code":0,"data":{"rpid":500}}`
		default:
			t.Fatalf("unexpected protocol request %s", req.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	service := &creatorAutomation{chat: f.handler.chat}
	a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: "123", Scope: "a", Cookie: b.cookie()}
	if err := writeBiliWorkNote(f.handler.home.dataDir, a, "BV1GJ411x7h7", "合成号主解释"); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(biliCreatorRecognition{Video: "BV1GJ411x7h7", CID: "43", SHA256: strings.Repeat("a", 64), Summary: scene, Frames: []float64{0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	cache := b.recognitionPath(a.ID, "BV1GJ411x7h7", "43")
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, raw, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	enabled, err := creatorledger.SaveSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	events := []creatorComment{
		{Work: "BV1GJ411x7h7", ID: "200", Root: "200", Text: "合成主评论", Time: now.Unix(), CanReply: true},
		{Work: "BV1GJ411x7h7", ID: "400", Root: "200", Text: "合成子评论", Time: now.Unix(), CanLike: true, CanReply: true},
	}
	if err := creatorledger.Collect(ctx, db, a.Scope, events, now); err != nil {
		t.Fatal(err)
	}
	round, err := creatorledger.Due(ctx, db, a.Scope, enabled, now)
	if err != nil || round == nil {
		t.Fatalf("round not due %v", err)
	}
	service.executeRound(t, ctx, db, a, enabled, *round)
	result := creatorRound{ID: round.ID}
	if err := creatorledger.LoadComments(ctx, db, a.Scope, &result); err != nil {
		t.Fatal(err)
	}
	if modelCalls != 1 || interpretations != 1 || likes != 1 || replies != 1 || result.Comments[1].Reply != "accepted" || result.Comments[1].Like != "accepted" {
		t.Fatalf("wrong outcome: model=%d likes=%d replies=%d events=%+v", modelCalls, likes, replies, result.Comments)
	}
	// A later comment joins the same window even after the previous actions finished.
	later := now.Add(10 * time.Minute)
	if err := creatorledger.Collect(ctx, db, a.Scope, []creatorComment{
		{Work: round.Work, ID: "600", Root: "600", Text: "hello", Time: later.Unix(), CanLike: true, CanReply: true},
	}, later); err != nil {
		t.Fatal(err)
	}
	more, err := creatorledger.Due(ctx, db, a.Scope, enabled, later)
	if err != nil || more == nil || more.ID != round.ID || len(more.Comments) != 3 ||
		more.Comments[2].Like != "queued" || more.Comments[2].Reply != "queued" {
		t.Fatalf("new comment didn't join the open window: %+v %v", more, err)
	}
	// A fresh workbench instance reads the file and never queries the provider.
	before := details
	cached, err := (&biliWorkbench{}).creatorReplyContext(ctx, f.handler.home, a, "BV1GJ411x7h7")
	if err != nil || cached.Description != "合成作品简介" || cached.Recognition != scene || details != before {
		t.Fatalf("work context was not reused: %+v %v", cached, err)
	}
	other := a
	other.ID = "other-account"
	if _, err := readCreatorWorkContext(f.handler.home.dataDir, other, "BV1GJ411x7h7", ""); err == nil {
		t.Fatal("work context was exposed to another account")
	}

	service.executeRound(t, ctx, db, a, enabled, result)
	if modelCalls != 1 || interpretations != 1 || likes != 1 || replies != 1 {
		t.Fatal("second pass repeated an accepted operation")
	}
}

func TestCreatorDouyinContextKeepsMultilineDescription(t *testing.T) {
	title, desc := douyinCreatorWorkDescription("作品编号 123\n可见范围 公开\n标题 作品\n简介 第一行\n第二行\n创建时间 2026-11-30T15:10:11+08:00")
	if title != "作品" || desc != "第一行\n第二行" {
		t.Fatalf("metadata was not separated: %q %q", title, desc)
	}
}

func TestCreatorOneClickLikeKeepsReplyRetryTime(t *testing.T) {
	ctx := t.Context()
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Truncate(time.Second)
	settings, err := creatorledger.SaveSettings(ctx, db, "test", creatorAutomationSettings{Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	event := creatorComment{Work: "video", ID: "42", Time: now.Unix(), CanLike: true, CanReply: true}
	if err := creatorledger.Collect(ctx, db, "test", []creatorComment{event}, now); err != nil {
		t.Fatal(err)
	}
	retry := now.Add(6 * time.Minute)
	if _, err := db.ExecContext(ctx, "UPDATE round SET next=?", retry.Unix()); err != nil {
		t.Fatal(err)
	}
	if n, err := creatorledger.QueueManual(ctx, db, "test", "video", true, false, now.Add(time.Second)); err != nil || n != 1 {
		t.Fatalf("one-click like: %d %v", n, err)
	}
	round, err := creatorledger.Due(ctx, db, "test", settings, now.Add(time.Second))
	if err != nil || round == nil || !round.Manual || len(round.Comments) != 1 {
		t.Fatalf("missing manual round: %+v %v", round, err)
	}
	actual := round.Comments[0]
	if actual.Like != "queued" || actual.Reply != "queued" || actual.ReplyAfter != retry.Unix() ||
		creatorledger.ActionEnabled(round.Manual, actual.ReplyAfter, settings.Replies, now.Add(time.Second)) {
		t.Fatalf("the automatic reply was expedited: %+v", actual)
	}
	if err := creatorledger.SaveOutcome(ctx, db, "test", actual, "like_state", "accepted"); err != nil {
		t.Fatal(err)
	}
	if early, err := creatorledger.Due(ctx, db, "test", settings, now.Add(5*time.Minute)); err != nil || early != nil {
		t.Fatalf("automatic reply was selected early: %+v %v", early, err)
	}
	if due, err := creatorledger.Due(ctx, db, "test", settings, retry); err != nil || due == nil {
		t.Fatalf("automatic reply was lost: %+v %v", due, err)
	}
}

func TestCreatorBiliHumanActionsSupersedeQueuedAutomation(t *testing.T) {
	ctx, data := t.Context(), t.TempDir()
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	setting, err := creatorledger.SaveSettings(ctx, db, "owner", creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	const work = "BV1GJ411x7h7"
	parent := creatorComment{Work: work, ID: "11", Root: "11", Time: now.Unix(), CanLike: true, CanReply: true}
	child := creatorComment{Work: work, ID: "12", Root: "11", Time: now.Unix(), CanLike: true, CanReply: true}
	if err := syncBiliHumanAction(ctx, data, "owner", biliWorkbenchInput{Action: "like", BVID: work, Root: "11", Target: "12"}); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.Collect(ctx, db, "owner", []creatorComment{parent, child}, now); err != nil {
		t.Fatal(err)
	}
	round, err := creatorledger.Due(ctx, db, "owner", setting, now)
	if err != nil || round == nil {
		t.Fatalf("no pending round: %v", err)
	}
	if err := syncBiliHumanAction(ctx, data, "owner", biliWorkbenchInput{Action: "reply", BVID: work, Root: "11", Target: "12", Message: "手动回复"}); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.SaveOutcome(ctx, db, "owner", child, "draft", "迟到的自动草稿"); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"like_state", "reply_state"} {
		queued, err := creatorledger.ActionQueued(ctx, db, "owner", round.ID, child, field)
		if err != nil || queued {
			t.Fatalf("stale automated %s still allowed: %t %v", field, queued, err)
		}
	}
	if err := creatorledger.LoadComments(ctx, db, "owner", round); err != nil {
		t.Fatal(err)
	}
	for _, row := range round.Comments {
		if row.ID == parent.ID && (row.Like != "queued" || row.Reply != "queued") {
			t.Fatalf("unrelated parent changed: %+v", row)
		}
		if row.ID == child.ID && (row.Reply != "accepted" || row.Like != "manual_unliked" || row.Draft != "手动回复") {
			t.Fatalf("child outcomes incorrect: %+v", row)
		}
	}
}

func TestCreatorDouyinManualScanWaitsForActiveRound(t *testing.T) {
	f, manager, _ := syntheticNoticeFixture(t, true)
	c := &creatorAutomation{chat: f.handler.chat}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	account, err := c.account(ctx, "douyin")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scans := make(chan stationbrowser.DouyinNoticeRequest, 1)
	manager.readNotice = func(_ context.Context, _ string, in stationbrowser.DouyinNoticeRequest, authorize func() error) (stationbrowser.DouyinNoticePage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinNoticePage{}, err
		}
		scans <- in
		return stationbrowser.DouyinNoticePage{Account: in.Account, PagesRead: 2, HasMore: true, Progress: "next_unavailable"}, nil
	}
	scan := func(ctx context.Context) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/creator-rounds", strings.NewReader(`{"action":"scan"}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.handleAction(w, req, ctx, db, account)
		return w
	}
	gate := c.douyin.operationGate()
	gate <- struct{}{}
	waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Millisecond)
	w := scan(waitCtx)
	cancelWait()
	if w.Code != http.StatusGatewayTimeout || len(scans) != 0 {
		t.Fatalf("canceled scan crossed the active round: %d %s", w.Code, w.Body.String())
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- scan(ctx) }()
	select {
	case result := <-done:
		t.Fatalf("manual scan was rejected while a round was active: %d %s", result.Code, result.Body.String())
	case <-time.After(30 * time.Millisecond):
	}
	<-gate
	select {
	case result := <-done:
		var report struct {
			NoticeBatches int    `json:"notice_batches"`
			HasMore       bool   `json:"has_more"`
			Progress      string `json:"scan_progress"`
		}
		err := json.Unmarshal(result.Body.Bytes(), &report)
		if result.Code != http.StatusOK || len(scans) != 1 || err != nil ||
			report.NoticeBatches != 2 || !report.HasMore || report.Progress != "next_unavailable" {
			t.Fatalf("manual scan did not preserve partial coverage: %d %s, err=%v", result.Code, result.Body.String(), err)
		}
		in := <-scans
		if !in.AllowMarkRead || in.Account != account.ID {
			t.Fatalf("manual scan lost account or permissions: %+v", in)
		}
	case <-ctx.Done():
		t.Fatal("manual scan did not resume after the active round")
	}
}

func TestCreatorManualRoundPrecedesOlderAutomaticRound(t *testing.T) {
	ctx := t.Context()
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	settings, err := creatorledger.SaveSettings(ctx, db, "scope", creatorAutomationSettings{Likes: true}, start)
	if err != nil {
		t.Fatal(err)
	}
	events := []creatorComment{
		{Work: "older", ID: "1", Time: start.Unix(), Seen: start.Unix(), CanLike: true},
		{Work: "selected", ID: "2", Time: start.Unix(), Seen: start.Unix(), CanLike: true},
	}
	if err := creatorledger.Collect(ctx, db, "scope", events, start); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if count, err := creatorledger.QueueManual(ctx, db, "scope", "selected", true, false, now); err != nil || count != 1 {
		t.Fatalf("queue = %d, %v", count, err)
	}
	round, err := creatorledger.Due(ctx, db, "scope", settings, now)
	if err != nil || round == nil || !round.Manual || round.Work != "selected" {
		t.Fatalf("explicit action did not run first: %+v %v", round, err)
	}
}

func TestBiliReplyReviewReservesUnansweredAndQueuesOnlyApprovedText(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	const work = "BV1GJ411x7h7"
	posted := time.Now().Unix()
	platformWrites, modelCalls := 0, 0
	enteredModel := make(chan struct{})
	finishModel := make(chan struct{})
	b := ownBiliFixture(t, func(req *http.Request) string {
		switch req.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			return fmt.Sprintf(`{"code":0,"data":{"page":{"count":3},"replies":[
{"rpid":100,"ctime":%d,"oid":42,"type":1,"root":0,"mid":901,"rcount":5,"content":{"message":"合成主评论"}},
{"rpid":200,"ctime":%d,"oid":42,"type":1,"root":0,"mid":902,"rcount":1,"content":{"message":"合成已回复主评论"}},
{"rpid":300,"ctime":%d,"oid":42,"type":1,"root":0,"mid":903,"rcount":0,"content":{"message":"另一条未回复主评论"}}]}}`, posted, posted, posted)
		case "/x/v2/reply/reply":
			if req.URL.Query().Get("root") == "300" {
				return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":300,"oid":42,"type":1,"root":0,"mid":903,"content":{"message":"另一条未回复主评论"}},"replies":[]}}`
			}
			if req.URL.Query().Get("root") == "200" {
				return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":200,"oid":42,"type":1,"root":0,"mid":902},"replies":[
{"rpid":201,"oid":42,"type":1,"root":200,"parent":200,"mid":123}]}}`
			}
			return fmt.Sprintf(`{"code":0,"data":{"page":{"count":5},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":901,"content":{"message":"合成主评论"}},"replies":[
{"rpid":101,"oid":42,"type":1,"root":100,"parent":103,"mid":123,"content":{"message":"此前号主发言"}},
{"rpid":102,"ctime":%d,"oid":42,"type":1,"root":100,"parent":101,"mid":901,"content":{"message":"合成回号主"}},
{"rpid":103,"oid":42,"type":1,"root":100,"parent":100,"mid":907,"content":{"message":"祖先但非回复目标"}},
{"rpid":104,"oid":42,"type":1,"root":100,"parent":101,"mid":905,"content":{"message":"合成已经回复过的子评论"}},
{"rpid":105,"oid":42,"type":1,"root":100,"parent":104,"mid":123,"content":{"message":"此前已回复"}}]}}`, posted-3600)
		case "/x/v2/reply/add":
			_ = req.ParseForm()
			if req.Form.Get("parent") != "300" || req.Form.Get("root") != "300" || req.Form.Get("message") != "手动改过的确认正文" {
				t.Fatalf("unexpected reviewed reply %v", req.Form)
			}
			platformWrites++
			return `{"code":0,"data":{"reply":{"rpid":110}}}`
		default:
			t.Fatalf("unexpected route %s", req.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(modelCtx context.Context, policy string, history []map[string]string) (string, error) {
			if strings.Contains(policy, "从创作者视角解读") {
				return "合成作品解读", nil
			}
			modelCalls++
			if modelCalls == 1 {
				close(enteredModel)
				select {
				case <-finishModel:
				case <-modelCtx.Done():
					return "", modelCtx.Err()
				}
			}
			var input struct {
				Comments []creatorReplyTarget `json:"comments"`
			}
			if err := json.Unmarshal([]byte(history[0]["content"]), &input); err != nil {
				t.Fatal(err)
			}
			if len(input.Comments) != 2 || input.Comments[0].ID != "100" || input.Comments[1].ID != "300" ||
				len(input.Comments[0].Chain) != 1 || len(input.Comments[1].Chain) != 1 {
				t.Fatalf("unexpected review targets %+v", input.Comments)
			}
			return `{"items":[{"id":"100","text":"主评论的草稿"},{"id":"300","text":"另一条主评论的草稿"}]}`, nil
		}), nil
	}
	c := &creatorAutomation{chat: f.handler.chat}
	a, err := c.account(ctx, "bilibili")
	if err != nil {
		t.Fatal(err)
	}
	data := f.handler.home.dataDir
	if err := writeCreatorWorkContext(data, a, creatorWorkContext{WorkID: work, Title: "合成作品", Recognition: "合成画面"}); err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	settings, err := creatorledger.SaveSettings(ctx, db, a.Scope, creatorAutomationSettings{Replies: true}, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	requestCtx, cancelRequest := context.WithCancel(ctx)
	response := httptest.NewRecorder()
	c.handleBiliReview(response, requestCtx, db, a, a.ID, work, "review-generate", nil, false)
	cancelRequest()
	if response.Code != http.StatusAccepted {
		t.Fatalf("generation did not return an accepted job: %d %s", response.Code, response.Body)
	}
	select {
	case <-enteredModel:
	case <-time.After(5 * time.Second):
		t.Fatal("model phase did not continue after closing the request")
	}
	gate := c.lane(a.App).operationGate()
	select {
	case gate <- struct{}{}:
		<-gate
	default:
		t.Fatal("model generation held the platform scan lane")
	}
	if status, err := c.startBiliReplyReview(a, work, true); err != nil || status.Phase != "drafting" || status.Total != 2 {
		t.Fatalf("retry did not reattach to active job: %+v %v", status, err)
	}
	if err := c.biliReviewJobs.setIgnored(ctx, db, a.Scope, work, "300", true); err == nil {
		t.Fatal("changed active review")
	}
	close(finishModel)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		status := c.biliReviewJobs.view(a.Scope, work)
		if status.State != "running" {
			if status.State != "completed" || status.Processed != 2 {
				t.Fatalf("unexpected terminal progress: %+v", status)
			}
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("draft job did not finish")
		case <-tick.C:
		}
	}
	if err := c.buildBiliReplyReview(ctx, db, a, work, false, func(string, int, int) {}); err != nil || modelCalls != 1 || platformWrites != 0 {
		t.Fatalf("review was regenerated or sent: model=%d writes=%d err=%v", modelCalls, platformWrites, err)
	}
	if due, err := creatorledger.Due(ctx, db, a.Scope, settings, now.Add(time.Minute)); due != nil || err != nil {
		t.Fatalf("automatic sender picked up a held review: %+v %v", due, err)
	}
	if err := c.biliReviewJobs.setIgnored(ctx, db, a.Scope, work, "300", true); err != nil {
		t.Fatal(err)
	}
	if err := c.biliReviewJobs.setIgnored(ctx, db, a.Scope, work, "100", true); err != nil {
		t.Fatal(err)
	}
	if err := c.buildBiliReplyReview(ctx, db, a, work, true, func(string, int, int) {}); err != nil || modelCalls != 1 {
		t.Fatal("ignored comments sent to model", err, modelCalls)
	}
	if count, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, []creatorReplyDraft{{ID: "300", Text: "旧窗口"}}, now); err != nil || count != 0 {
		t.Fatal("ignored draft queued", count, err)
	}
	for _, id := range []string{"100", "300"} {
		if err := c.biliReviewJobs.setIgnored(ctx, db, a.Scope, work, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.buildBiliReplyReview(ctx, db, a, work, false, func(string, int, int) {}); err != nil || modelCalls != 1 {
		t.Fatal("saved drafts lost", err, modelCalls)
	}
	if err := syncBiliHumanAction(ctx, data, a.Scope, biliWorkbenchInput{Action: "reply", BVID: work, Root: "100", Target: "100", Message: "本人已回复"}); err != nil {
		t.Fatal(err)
	}
	approved := []creatorReplyDraft{{ID: "100", Text: "不应覆盖本人回复"}, {ID: "300", Text: "手动改过的确认正文"}}
	now = time.Now()
	if count, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, approved, now); count != 1 || err != nil {
		t.Fatalf("queued wrong number of approved comments: %d %v", count, err)
	}
	if count, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, approved, now.Add(time.Second)); count != 0 || err != nil {
		t.Fatalf("repeat approval queued twice: %d %v", count, err)
	}
	if err := c.buildBiliReplyReview(ctx, db, a, work, false, func(string, int, int) {}); err != nil || modelCalls != 1 {
		t.Fatalf("generate took a confirmed reply back out of the sending queue: %v", err)
	}
	if due, err := creatorledger.Due(ctx, db, a.Scope, settings, now.Add(time.Second)); due != nil || err != nil {
		t.Fatalf("approval bypassed the first random delay: %+v %v", due, err)
	}
	due, err := creatorledger.Due(ctx, db, a.Scope, settings, now.Add(time.Minute))
	if err != nil || due == nil || len(due.Comments) != 1 || due.Comments[0].ID != "300" {
		t.Fatalf("approved round didn't become ready: %+v %v", due, err)
	}
	c.executeRound(t, ctx, db, a, settings, *due)
	if platformWrites != 1 || modelCalls != 1 {
		t.Fatalf("wrong reply count or regenerated at send: writes=%d model=%d", platformWrites, modelCalls)
	}
}

func TestBiliReviewIgnorePersistsByAccountAndWork(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	const work = "BV1GJ411x7h7"
	a := creatorPlatformAccount{App: "bilibili", ID: "123", Scope: "account-A"}
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := &creatorAutomation{}
	change := func(mid string, ignore bool) int {
		body := fmt.Sprintf(`{"action":"review-ignore","account_mid":"%s","work_id":"%s","comment_id":"100","ignored":%t}`, mid, work, ignore)
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		c.handleAction(resp, req, ctx, db, a)
		return resp.Code
	}
	if change("124", true) != 400 || change("123", true) != 200 || change("123", true) != 200 {
		t.Fatal("invalid account or idempotent write")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(scope, work string, count int) {
		t.Helper()
		current := a
		current.Scope = scope
		resp := httptest.NewRecorder()
		c.respondCreatorReview(resp, ctx, db, current, work)
		var result struct {
			IDs []string `json:"ignored_ids"`
		}
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &result) != nil || len(result.IDs) != count || count > 0 && result.IDs[0] != "100" {
			t.Fatal(resp.Body.String())
		}
	}
	check(a.Scope, work, 1)
	check("account-B", work, 0)
	check(a.Scope, "BV1GJ411x7h8", 0)
	if change(a.ID, false) != 200 {
		t.Fatal("undo")
	}
	check(a.Scope, work, 0)
}

func TestBiliReviewRetainsLegacyThreadDraft(t *testing.T) {
	ctx := t.Context()
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "BV1GJ411x7h7"
	a := creatorPlatformAccount{App: "bilibili", Scope: "scope"}
	events := []creatorComment{{Work: work, Root: "100", ID: "100", CanReply: true}, {Work: work, Root: "100", ID: "101", CanReply: true}}
	if err := reserveBiliReview(ctx, db, a.Scope, work, events, map[string]creatorReplyTarget{"101": {ID: "101"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE event SET draft='旧稿' WHERE id='101'`); err != nil {
		t.Fatal(err)
	}
	if err := reserveBiliReview(ctx, db, a.Scope, work, events, map[string]creatorReplyTarget{"100": {ID: "100"}}); err != nil {
		t.Fatal(err)
	}
	out := httptest.NewRecorder()
	(&creatorAutomation{}).respondCreatorReview(out, ctx, db, a, work)
	var result struct {
		Items  []creatorComment `json:"items"`
		Manual []creatorComment `json:"manual_items"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil || len(result.Items) != 1 || result.Items[0].ID != "100" || len(result.Manual) != 1 || result.Manual[0].Draft != "旧稿" {
		t.Fatal(err, out.Body.String())
	}
}

func TestBiliReviewDirectSendExcludesLaterBatch(t *testing.T) {
	const work = "BV1GJ411x7h7"
	ctx := t.Context()
	data := t.TempDir()
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scope := localCheckpointKey("creator-automation-v1", "fish", "owner", "bilibili", "123")
	events := []creatorComment{
		{Work: work, Root: "100", ID: "100", Text: "合成评论一", CanReply: true},
		{Work: work, Root: "200", ID: "200", Text: "合成评论二", CanReply: true},
	}
	if err := reserveBiliReview(ctx, db, scope, work, events, map[string]creatorReplyTarget{
		"100": {ID: "100"}, "200": {ID: "200"},
	}); err != nil {
		t.Fatal(err)
	}
	writes := 0
	b := ownBiliFixture(t, func(req *http.Request) string {
		switch req.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":901},"replies":[]}}`
		case "/x/v2/reply/add":
			_ = req.ParseForm()
			if req.Form.Get("parent") != "100" || req.Form.Get("message") != "合成单发" {
				t.Fatalf("incorrect direct send: %v", req.Form)
			}
			var state, operation string
			if err := db.QueryRowContext(ctx, "SELECT reply_state,operation FROM event WHERE scope=? AND work=? AND id='100'", scope, work).
				Scan(&state, &operation); err != nil || state != "uncertain" || operation != "direct:direct-send-test" {
				t.Fatalf("write started without the direct send claim: %q %q %v", state, operation, err)
			}
			writes++
			return `{"code":0,"data":{"reply":{"rpid":101}}}`
		default:
			t.Fatalf("unexpected route %s", req.URL.Path)
			return ""
		}
	})
	in := biliWorkbenchInput{Action: "reply", Kind: "video", BVID: work, Root: "100", Target: "100", Message: "合成单发",
		RequestID: "direct-send-test", AccountMID: "123", ReviewReply: true}
	for range 2 {
		out, err := b.sendReviewReply(ctx, data, "fish", "owner", in)
		if err != nil || biliMap(out)["state"] != "accepted" {
			t.Fatalf("direct send returned %v %v", out, err)
		}
	}
	if writes != 1 {
		t.Fatalf("direct reply wrote %d times", writes)
	}
	count, err := queueBiliApprovedReplies(ctx, db, scope, work, []creatorReplyDraft{
		{ID: "100", Text: "不应再发"}, {ID: "200", Text: "合成待发"},
	}, time.Now())
	if err != nil || count != 1 {
		t.Fatalf("batch failed to exclude sent reply: %d %v", count, err)
	}
	var state, message string
	if err := db.QueryRowContext(ctx, "SELECT reply_state,draft FROM event WHERE scope=? AND work=? AND id='100'", scope, work).
		Scan(&state, &message); err != nil || state != "accepted" || message != "合成单发" {
		t.Fatalf("direct status not retained: %q %q %v", state, message, err)
	}
}

func TestBiliCreatorKeywordFilterSkipsQueuedAndBatchInteractions(t *testing.T) {
	ctx := t.Context()
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	const scope, work = "bili-owner", "BV1GJ411x7h7"
	setting, err := creatorledger.SaveSettings(ctx, db, scope, creatorAutomationSettings{Likes: true, Replies: true}, now, "广告")
	if err != nil {
		t.Fatal(err)
	}
	first := creatorComment{Work: work, ID: "100", Root: "100", Text: "这是广告", Time: now.Unix(), CanLike: true, CanReply: true}
	second := creatorComment{Work: work, ID: "200", Root: "200", Text: "有人刷屏", Time: now.Unix(), CanLike: true, CanReply: true}
	third := creatorComment{Work: work, ID: "300", Root: "300", Text: "正常评论", Time: now.Unix(), CanLike: true, CanReply: true}
	events := []creatorComment{first, second, third}
	if err := creatorledger.Collect(ctx, db, scope, events, now); err != nil {
		t.Fatal(err)
	}
	setting, err = creatorledger.SaveSettings(ctx, db, scope, setting, now, "  广告\t刷屏　带\"引号 ")
	if err != nil || setting.Keywords != "广告 刷屏 带\"引号" {
		t.Fatalf("saved settings: %+v %v", setting, err)
	}
	if n, err := creatorledger.QueueManual(ctx, db, scope, work, true, false, now); err != nil || n != 1 {
		t.Fatalf("manual like queued %d, err %v", n, err)
	}
	targets := map[string]creatorReplyTarget{"100": {ID: "100"}, "200": {ID: "200"}, "300": {ID: "300"}}
	if err := reserveBiliReview(ctx, db, scope, work, events, targets); err != nil {
		t.Fatal(err)
	}
	if n, err := queueBiliApprovedReplies(ctx, db, scope, work, []creatorReplyDraft{{ID: "100", Text: "回复"}, {ID: "200", Text: "回复"}}, now); err != nil || n != 0 {
		t.Fatalf("filtered replies queued %d, err %v", n, err)
	}
	for _, id := range []string{"100", "200"} {
		var like, reply string
		err := db.QueryRowContext(ctx, "SELECT like_state,reply_state FROM event WHERE scope=? AND id=?", scope, id).Scan(&like, &reply)
		if err != nil || like != "filtered" || reply != "filtered" {
			t.Fatalf("comment %s outcome %q/%q, %v", id, like, reply, err)
		}
	}
	if _, err := creatorledger.SaveSettings(ctx, db, scope, setting, now, ""); err != nil {
		t.Fatal(err)
	}
	if n, err := creatorledger.QueueManual(ctx, db, scope, work, true, false, now.Add(time.Second)); err != nil || n != 2 {
		t.Fatalf("after clearing filter queued %d, err %v", n, err)
	}
}

func TestBiliReviewEnqueuesAndCanCancelWhileWorkerBusy(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	b := ownBiliFixture(t, func(r *http.Request) string {
		t.Errorf("enqueue or cancel contacted B 站: %s", r.URL.Path)
		return ""
	})
	f.handler.home.biliWorkbench = b
	c := &creatorAutomation{chat: f.handler.chat}
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: "123", Fish: owner.FishID, Owner: owner.ID, Scope: "test-scope", Cookie: b.cookie()}
	const work = "BV1GJ411x7h7"
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	events := []creatorComment{
		{Work: work, ID: "100", Root: "100", CanReply: true},
		{Work: work, ID: "200", Root: "200", CanReply: true},
	}
	targets := map[string]creatorReplyTarget{"100": {ID: "100"}}
	if err := reserveBiliReview(ctx, db, a.Scope, work, events, targets); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE event SET draft='旧草稿',like_state='accepted' WHERE id='100'"); err != nil {
		t.Fatal(err)
	}
	if err := reserveBiliReview(ctx, db, a.Scope, work, events, targets); err != nil {
		t.Fatal(err)
	}
	if needs, err := readBiliReviewTargets(ctx, db, a.Scope, work, targets, false); err != nil || len(needs) != 0 {
		t.Fatalf("continuation must preserve existing draft: %v %v", needs, err)
	}
	if needs, err := readBiliReviewTargets(ctx, db, a.Scope, work, targets, true); err != nil || len(needs) != 1 {
		t.Fatalf("existing draft was not marked for regeneration: %v %v", needs, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE round SET state='running' WHERE scope=?", a.Scope); err != nil {
		t.Fatal(err)
	}
	gate := c.lane("bilibili").operationGate()
	gate <- struct{}{}
	defer func() { <-gate }()
	call := func(body string) map[string]any {
		t.Helper()
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.handleAction(w, req, short, db, a)
		result := map[string]any{}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
			t.Fatalf("request %s returned %d %s", body, w.Code, w.Body.String())
		}
		return result
	}
	out := call(`{"action":"review-confirm","account_mid":"123","work_id":"BV1GJ411x7h7","drafts":[{"id":"100","text":"重新生成的草稿"}]}`)
	id, _ := out["round_id"].(string)
	if !creatorledger.ValidRoundID(id) || out["queued"] != float64(1) {
		t.Fatalf("round was not created immediately: %v", out)
	}
	call(fmt.Sprintf(`{"action":"round-cancel","account_mid":"123","round_id":%q}`, id))
	var state, like, reply string
	err = db.QueryRowContext(ctx, "SELECT r.state,e.like_state,e.reply_state FROM round r JOIN event e ON e.round=r.id WHERE r.id=?", id).Scan(&state, &like, &reply)
	if err != nil || state != "cancelled" || like != "accepted" || reply != "cancelled" {
		t.Fatalf("cancel did not preserve the accepted like: %q %q %q %v", state, like, reply, err)
	}
	zone := time.FixedZone("Asia/Shanghai", 8*60*60)
	now := time.Unix(int64(out["round_start"].(float64)), 0).In(zone)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	visible := func() bool {
		t.Helper()
		rounds, _, err := creatorledger.List(ctx, db, a.Scope, day, "", 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, round := range rounds {
			if round.ID == id {
				return true
			}
		}
		return false
	}
	if !visible() {
		t.Fatal("cancelled round should remain visible")
	}
	call(fmt.Sprintf(`{"action":"round-hide","account_mid":"123","round_id":%q}`, id))
	if visible() {
		t.Fatal("hidden round was still listed")
	}
}

func TestBiliRoundSkipsTargetMissingFromVerifiedThread(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":901},"replies":[]}}`
		default:
			t.Errorf("unexpected platform operation: %s", r.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: "123", Fish: owner.FishID, Owner: owner.ID, Scope: "test-scope"}
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "BV1GJ411x7h7"
	event := creatorComment{Work: work, ID: "101", Root: "100", CanReply: true, Like: "accepted"}
	if err := reserveBiliReview(ctx, db, a.Scope, work, []creatorComment{event}, map[string]creatorReplyTarget{"101": {ID: "101"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	if _, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, []creatorReplyDraft{{ID: "101", Text: "合成草稿"}}, now); err != nil {
		t.Fatal(err)
	}
	setting := creatorAutomationSettings{}
	due, err := creatorledger.Due(ctx, db, a.Scope, setting, time.Now())
	if err != nil || due == nil {
		t.Fatalf("round missing: %v %v", due, err)
	}
	c := &creatorAutomation{chat: f.handler.chat}
	c.executeRound(t, ctx, db, a, setting, *due)
	var state, like, reply, draft string
	err = db.QueryRowContext(ctx, "SELECT r.state,e.like_state,e.reply_state,e.draft FROM round r JOIN event e ON e.round=r.id WHERE r.id=?", due.ID).
		Scan(&state, &like, &reply, &draft)
	if err != nil || state != "completed" || like != "accepted" || reply != "unavailable" || draft != "" {
		t.Fatalf("missing target did not settle cleanly: %q %q %q %q %v", state, like, reply, draft, err)
	}
}

func TestCreatorDouyinReviewUsesCommentIDsAndQueuesWhileBusy(t *testing.T) {
	f, _, view := syntheticNoticeFixture(t, true)
	view = enableSyntheticDouyinComments(t, f, view, true)
	if code, result := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_interactions", "revision": view["revision"], "allow_replies": true}, true); code != 200 {
		t.Fatalf("could not authorize fixture: %d %v", code, result)
	}
	ctx := t.Context()
	c := &creatorAutomation{chat: f.handler.chat}
	a, err := c.account(ctx, "douyin")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "200"
	if !a.Douyin.RepliesEnabled {
		t.Fatal("test fixture must authorize replies")
	}
	if err := creatorledger.Collect(ctx, db, a.Scope, []creatorComment{{Work: work, ID: "800", Root: "300", CanReply: true}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	relation := localDouyinRoundRelationResult{CID: "300", ReplyID: "100", Text: "合成回复目标"}
	if reserved, err := reserveDouyinReview(ctx, db, a.Scope, work, "800", relation, false); !reserved || err != nil {
		t.Fatalf("could not reserve: %t %v", reserved, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE event SET draft='旧草稿' WHERE id='800'"); err != nil {
		t.Fatal(err)
	}
	if reserved, err := reserveDouyinReview(ctx, db, a.Scope, work, "800", relation, true); !reserved || err != nil {
		t.Fatalf("old draft was not marked for regeneration: %t %v", reserved, err)
	}
	rc := httptest.NewRecorder()
	c.respondCreatorReview(rc, ctx, db, a, work)
	var review struct {
		Items []creatorComment `json:"items"`
	}
	if err := json.Unmarshal(rc.Body.Bytes(), &review); err != nil || len(review.Items) != 1 ||
		review.Items[0].ID != "300" || review.Items[0].Root != "100" || review.Items[0].Draft != "" {
		t.Fatalf("wanted platform comment and thread, got %s %v", rc.Body.String(), err)
	}
	gate := c.lane("douyin").operationGate()
	gate <- struct{}{}
	defer func() { <-gate }()
	action := func(values map[string]any, status int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(values)
		req := httptest.NewRequest(http.MethodPost, "/creator-rounds", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		c.handleAction(w, req, short, db, a)
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || w.Code != status {
			t.Fatalf("unexpected action response %d %s", w.Code, w.Body.String())
		}
		return out
	}
	action(map[string]any{"action": "batch", "work_id": work, "replies": true}, 400)
	approve := map[string]any{"action": "review-confirm", "work_id": work, "account_revision": a.Douyin.Revision,
		"drafts": []creatorReplyDraft{{ID: "300", Text: "审核后的草稿"}}}
	out := action(approve, 200)
	id, _ := out["round_id"].(string)
	if !creatorledger.ValidRoundID(id) || out["queued"] != float64(1) {
		t.Fatalf("expected queued round while worker busy: %v", out)
	}
	if out = action(approve, 200); out["queued"] != float64(0) {
		t.Fatalf("approval replay duplicated a reply: %v", out)
	}
	action(map[string]any{"action": "round-cancel", "round_id": id, "account_revision": a.Douyin.Revision}, 200)
	var state, reply string
	err = db.QueryRowContext(ctx, "SELECT r.state,e.reply_state FROM round r JOIN event e ON e.round=r.id WHERE r.id=? AND e.id='800'", id).Scan(&state, &reply)
	if err != nil || state != "cancelled" || reply != "cancelled" {
		t.Fatalf("cancelled reply still runnable: %s %s %v", state, reply, err)
	}
}

func TestBiliReviewTimeoutPersistsPartialBatchAndRetriesOnlyUnfinished(t *testing.T) {
	targets := []creatorReplyTarget{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}}
	var batches, saved []string
	var processed int
	err := fillBiliReplyDrafts(t.Context(), targets, 4,
		func(ctx context.Context, batch []creatorReplyTarget) ([]creatorReplyDraft, error) {
			if _, hasDeadline := ctx.Deadline(); !hasDeadline {
				t.Fatal("model batch must have its own timeout")
			}
			var ids string
			var result []creatorReplyDraft
			for _, row := range batch {
				ids += row.ID
				result = append(result, creatorReplyDraft{ID: row.ID, Text: "合成草稿"})
			}
			batches = append(batches, ids)
			if len(batches) == 1 {
				return result[1:2], context.DeadlineExceeded
			}
			return result, nil
		},
		func(drafts []creatorReplyDraft) error {
			for _, draft := range drafts {
				saved = append(saved, draft.ID)
			}
			return nil
		}, func(count int) { processed = count })
	if err != nil || processed != 4 || strings.Join(batches, ",") != "1234,13,4" || strings.Join(saved, "") != "2134" {
		t.Fatalf("unexpected timeout recovery: batches=%v saved=%v processed=%d err=%v", batches, saved, processed, err)
	}
}

func TestBiliRoundSkips12006FromThreadWithoutRetry(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":12006,"message":"没有该评论"}`
		default:
			t.Errorf("unexpected platform operation: %s", r.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: "123", Fish: owner.FishID, Owner: owner.ID, Scope: "test-scope"}
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "BV1GJ411x7h7"
	event := creatorComment{Work: work, ID: "101", Root: "100", CanReply: true, Like: "accepted"}
	if err := reserveBiliReview(ctx, db, a.Scope, work, []creatorComment{event}, map[string]creatorReplyTarget{"101": {ID: "101"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	if _, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, []creatorReplyDraft{{ID: "101", Text: "合成草稿"}}, now); err != nil {
		t.Fatal(err)
	}
	setting := creatorAutomationSettings{}
	due, err := creatorledger.Due(ctx, db, a.Scope, setting, time.Now())
	if err != nil || due == nil {
		t.Fatalf("round missing: %v %v", due, err)
	}
	c := &creatorAutomation{chat: f.handler.chat}
	c.executeRound(t, ctx, db, a, setting, *due)
	var state, like, reply, draft string
	err = db.QueryRowContext(ctx, "SELECT r.state,e.like_state,e.reply_state,e.draft FROM round r JOIN event e ON e.round=r.id WHERE r.id=?", due.ID).
		Scan(&state, &like, &reply, &draft)
	if err != nil || state != "completed" || like != "accepted" || reply != "unavailable" || draft != "" {
		t.Fatalf("missing target did not settle cleanly: %q %q %q %q %v", state, like, reply, draft, err)
	}
}

func TestBiliRoundSkips12006WhenTargetDisappearsDuringSubmission(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":123},"replies":[{"rpid":101,"oid":42,"type":1,"root":100,"parent":100,"mid":901}]}}`
		case "/x/v2/reply/add":
			return `{"code":12006,"message":"没有该评论"}`
		default:
			t.Errorf("unexpected platform operation: %s", r.URL.Path)
			return ""
		}
	})
	f.handler.home.biliWorkbench = b
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: "123", Fish: owner.FishID, Owner: owner.ID, Scope: "test-scope"}
	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "BV1GJ411x7h7"
	event := creatorComment{Work: work, ID: "101", Root: "100", CanReply: true, Like: "accepted"}
	if err := reserveBiliReview(ctx, db, a.Scope, work, []creatorComment{event}, map[string]creatorReplyTarget{"101": {ID: "101"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	if _, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, []creatorReplyDraft{{ID: "101", Text: "合成草稿"}}, now); err != nil {
		t.Fatal(err)
	}
	setting := creatorAutomationSettings{}
	due, err := creatorledger.Due(ctx, db, a.Scope, setting, time.Now())
	if err != nil || due == nil {
		t.Fatalf("round missing: %v %v", due, err)
	}
	c := &creatorAutomation{chat: f.handler.chat}
	c.executeRound(t, ctx, db, a, setting, *due)
	var state, like, reply, draft string
	err = db.QueryRowContext(ctx, "SELECT r.state,e.like_state,e.reply_state,e.draft FROM round r JOIN event e ON e.round=r.id WHERE r.id=?", due.ID).
		Scan(&state, &like, &reply, &draft)
	if err != nil || state != "completed" || like != "accepted" || reply != "unavailable" || draft != "" {
		t.Fatalf("missing target did not settle cleanly: %q %q %q %q %v", state, like, reply, draft, err)
	}
}

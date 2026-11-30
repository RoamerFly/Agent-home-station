package station

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
)

func TestCreatorLedgerGroupsFirstArrivalAndKeepsActionEpochs(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 11, 30, 19, 1, 0, 0, time.FixedZone("Asia/Shanghai", 28800))
	s, err := saveCreatorSettings(ctx, db, "a", creatorAutomationSettings{Likes: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	s.Replies = true
	s, err = saveCreatorSettings(ctx, db, "a", s, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	one := creatorComment{Work: "work", ID: "101", Seen: now.Unix(), Time: now.Unix(), Text: "first", CanLike: true, CanReply: true}
	two := creatorComment{Work: "work", ID: "102", Seen: now.Add(29 * time.Minute).Unix(), Time: now.Add(20 * time.Minute).Unix(), Text: "second", CanLike: true, CanReply: true}
	three := creatorComment{Work: "work", ID: "103", Seen: now.Add(30 * time.Minute).Unix(), Time: now.Add(30 * time.Minute).Unix(), Text: "third", CanLike: true, CanReply: true}
	foreign := two
	foreign.Work = "other"
	if err := collectCreatorComments(ctx, db, "a", []creatorComment{one, two, three, foreign}, now); err != nil {
		t.Fatal(err)
	}
	if err := collectCreatorComments(ctx, db, "a", []creatorComment{one}, now.Add(time.Hour)); err != nil {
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
	due, err := dueCreatorRound(ctx, after, "a", s, now.Add(29*time.Minute))
	if err != nil || due != nil {
		t.Fatalf("started before window closed: %v %v", due, err)
	}
	due, err = dueCreatorRound(ctx, after, "a", s, now.Add(30*time.Minute))
	if err != nil || due == nil || len(due.Comments) != 2 {
		t.Fatalf("expected two comments in recovered first round: %+v %v", due, err)
	}
	if due.Comments[0].Reply != "off" || due.Comments[0].Like != "queued" ||
		due.Comments[1].Reply != "queued" || due.Comments[0].Seen != now.Unix() {
		t.Fatalf("first receipt or independent action baseline changed: %+v", due.Comments)
	}
	if rounds, err := listCreatorRounds(ctx, after, "other-account", now.Truncate(24*time.Hour), 0); err != nil || len(rounds) != 0 {
		t.Fatal("account leaked rounds")
	}
}

func TestCreatorBiliRoundUsesOneModelAndSendsOnlyVerifiedParent(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	modelCalls, likes, replies := 0, 0, 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, _ string, history []map[string]string) (string, error) {
			modelCalls++
			if len(history) != 1 || strings.Count(history[0]["content"], "合成作品标题") != 1 ||
				!strings.Contains(history[0]["content"], "合成子评论") {
				t.Fatalf("bad grouped model input %v", history)
			}
			return `[{"id":"400","text":"子评论回复"},{"id":"200","text":"主评论回复"}]`, nil
		}), nil
	}
	b := ownBiliFixture(t, func(req *http.Request) string {
		switch req.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"aid":42,"owner":{"mid":123},"title":"合成作品标题","desc":"合成作品简介"}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"root":{"rpid":200,"oid":42,"type":1,"root":0,"mid":999},"replies":[
{"rpid":300,"oid":42,"type":1,"root":200,"parent":200,"mid":123},
{"rpid":400,"oid":42,"type":1,"root":200,"parent":300,"mid":888}]}}`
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
	db, err := openCreatorLedger(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	enabled, err := saveCreatorSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: true, Replies: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	events := []creatorComment{
		{Work: "BV1GJ411x7h7", ID: "200", Root: "200", Text: "合成主评论", Time: now.Unix(), CanReply: true},
		{Work: "BV1GJ411x7h7", ID: "400", Root: "200", Text: "合成子评论", Time: now.Unix(), CanLike: true, CanReply: true},
	}
	if err := collectCreatorComments(ctx, db, a.Scope, events, now); err != nil {
		t.Fatal(err)
	}
	round, err := dueCreatorRound(ctx, db, a.Scope, enabled, now.Add(creatorRoundWindow))
	if err != nil || round == nil {
		t.Fatalf("round not due %v", err)
	}
	service.executeRound(ctx, db, a, enabled, *round)
	result := creatorRound{ID: round.ID}
	if err := creatorRoundComments(ctx, db, a.Scope, &result); err != nil {
		t.Fatal(err)
	}
	if modelCalls != 1 || likes != 1 || replies != 1 || result.Comments[1].Reply != "accepted" || result.Comments[1].Like != "accepted" {
		t.Fatalf("wrong outcome: model=%d likes=%d replies=%d events=%+v", modelCalls, likes, replies, result.Comments)
	}
	service.executeRound(ctx, db, a, enabled, result)
	if modelCalls != 1 || likes != 1 || replies != 1 {
		t.Fatal("second pass repeated an accepted operation")
	}
}

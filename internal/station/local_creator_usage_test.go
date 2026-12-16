package station

import (
	"math"
	"net/http"
	"os"
	"testing"
	"time"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	"wechat-bot/internal/billing"
	"wechat-bot/internal/deepseek"
)

func TestCreatorUsageBoardSeparatesDateAppAndVideo(t *testing.T) {
	f, _ := newLocalDouyinWebFixture(t, biliapp.New(t.TempDir()).Registration())
	initializeDouyinWeb(t, f)
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	const video = "BV1GJ411x7h7"
	before := time.Date(2026, 12, 1, 15, 59, 59, 0, time.UTC)
	after := before.Add(time.Second)
	data := f.handler.home.dataDir
	usage := func(app, scopeOwner, work, category string, value deepseek.Usage, costs ...map[string]float64) {
		var estimated map[string]float64
		if len(costs) != 0 {
			estimated = costs[0]
		}
		creatorUsageObserver(data, owner.FishID, scopeOwner, app, work, category)(value, estimated)
	}
	usage("bilibili", owner.ID, video, "vision", deepseek.Usage{Time: before, Reported: true, Input: 70, Output: 10}, map[string]float64{"CNY": 0.1})
	usage("bilibili", owner.ID, video, "replies", deepseek.Usage{Time: after, Reported: true, Input: 50, Output: 12, CacheHit: 7}, map[string]float64{"CNY": 0.05})
	usage("bilibili", owner.ID, video, "replies", deepseek.Usage{Time: after})
	usage("bilibili", owner.ID, "", "chat", deepseek.Usage{Time: after, Reported: true, Input: 20, Output: 5})
	usage("bilibili", owner.ID, "BV1GJ411x7h8", "understanding", deepseek.Usage{Time: after, Reported: true, Input: 15, Output: 3}, map[string]float64{"USD": 0.04})
	usage("douyin", owner.ID, "", "chat", deepseek.Usage{Time: after, Reported: true, Input: 100, Output: 7})
	usage("bilibili", "another-owner", video, "replies", deepseek.Usage{Time: after, Reported: true, Input: 200, Output: 7})

	check := func(route string, requests, input, output, cache, reported float64, categories int) {
		t.Helper()
		status, doc := f.request("GET", "/api/local/apps/"+route, nil, true)
		if status != http.StatusOK {
			t.Fatalf("%s returned %d %+v", route, status, doc)
		}
		total := doc["total"].(map[string]any)
		if total["requests"] != requests || total["input_tokens"] != input || total["output_tokens"] != output ||
			total["cache_hit_tokens"] != cache || total["reported_requests"] != reported || len(doc["items"].([]any)) != categories {
			t.Fatalf("%s totals: %+v", route, doc)
		}
	}
	const base = "bilibili/workbench/usage?date="
	check(base+"2026-12-01&work_id="+video, 1, 70, 10, 0, 1, 1)
	check(base+"2026-12-02&work_id="+video, 2, 50, 12, 7, 1, 1)
	check(base+"2026-12-02", 4, 85, 20, 7, 3, 3)
	check(base+"all", 5, 155, 30, 7, 4, 4)
	check(base+"all&work_id="+video, 3, 120, 22, 7, 2, 2)
	check(base+"2026-11-30", 0, 0, 0, 0, 0, 0)
	check("douyin/workbench/usage?date=2026-12-02", 1, 100, 7, 0, 1, 1)
	_, cumulative := f.request("GET", "/api/local/apps/"+base+"all", nil, true)
	total := cumulative["total"].(map[string]any)
	if math.Abs(total["estimated_cny"].(float64)-0.15) > 1e-9 || total["estimated_usd"] != 0.04 ||
		total["priced_cny_requests"] != 2.0 || total["priced_usd_requests"] != 1.0 {
		t.Fatalf("bad currency or priced counts: %+v", total)
	}
	if code, _ := f.request("GET", "/api/local/model/balance", nil, true); code != http.StatusConflict {
		t.Fatalf("balance without a credential returned %d", code)
	}
	if code, _ := f.request("GET", "/api/local/apps/"+base+"2026-02-31", nil, true); code != http.StatusBadRequest {
		t.Fatalf("invalid usage date returned %d", code)
	}
	if code, _ := f.request("GET", "/api/local/apps/"+base+"2026-12-02&work_id=invalid", nil, true); code != http.StatusBadRequest {
		t.Fatalf("invalid usage work returned %d", code)
	}
}

func TestCreatorUsageUsesWorkstationPriceForActualModel(t *testing.T) {
	f, _ := newLocalDouyinWebFixture(t, biliapp.New(t.TempDir()).Registration())
	initializeDouyinWeb(t, f)
	chat := f.handler.chat
	settings, err := chat.models.View()
	if err != nil {
		t.Fatal(err)
	}
	settings, err = chat.models.Save(LocalModelInput{LocalModelSettings: settings, APIKey: "synthetic-test-model-credential"})
	if err != nil {
		t.Fatal(err)
	}
	dir := stationBillingDir(f.handler.home.dataDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ledger, err := billing.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	config := chat.models.creatorBillingConfig(settings)
	config.Model = "simulated-actual-model"
	if err := ledger.SetPrices(config, &billing.Prices{Currency: "CNY", Input: 2, CacheHit: 1, Output: 4}); err != nil {
		t.Fatal(err)
	}
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID}
	const work = "BV1GJ411x7h7"
	stamp := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	chat.creatorTextUsage(settings, a, work, "replies")(deepseek.Usage{
		Model: config.Model, Time: stamp, Reported: true, Input: 50000, Output: 10000, CacheHit: 10000,
	})
	_, board := f.request("GET", "/api/local/apps/bilibili/workbench/usage?date=all&work_id="+work, nil, true)
	total := board["total"].(map[string]any)
	if math.Abs(total["estimated_cny"].(float64)-0.13) > 1e-9 || total["priced_cny_requests"] != 1.0 {
		t.Fatalf("unexpected fee: %+v", total)
	}
}

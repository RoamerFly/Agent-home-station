package station

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
)

func TestCreatorBiliInterestsReuseRecognizedOwnWorks(t *testing.T) {
	f := localChatFixture(t)
	const workID = "BV1GJ411x7h7"
	b := ownBiliFixture(t, func(r *http.Request) string {
		if r.Method != http.MethodGet || r.URL.Path != "/x/space/wbi/arc/search" || r.URL.Query().Get("ps") != "5" {
			t.Fatalf("unexpected interest source %s %s", r.Method, r.URL.Path)
		}
		return `{"code":0,"data":{"page":{"count":1},"list":{"vlist":[{"mid":123,"aid":42,"bvid":"BV1GJ411x7h7","title":"合成作品标题","description":"合成作品简介"},{"mid":999,"aid":43,"bvid":"BV1XJ411x7h7","title":"外部账号作品"}]}}}`
	})
	home := f.handler.home
	a, err := b.interestAccount(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCreatorWorkContext(home.dataDir, a, creatorWorkContext{
		WorkID: workID, Title: "合成作品标题", Recognition: "合成的视频识别",
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, _ string, history []map[string]string) (string, error) {
			calls++
			raw := history[0]["content"]
			if !strings.Contains(raw, "合成作品简介") || !strings.Contains(raw, "合成的视频识别") || strings.Contains(raw, "外部账号作品") {
				t.Fatalf("unexpected interest evidence %s", raw)
			}
			return "## 合成创作兴趣", nil
		}), nil
	}
	path := creatorWorkContextPath(home.dataDir, a, "创作兴趣")
	for i := 0; i < 2; i++ {
		page, err := b.creativeWorks(t.Context(), home.dataDir, a, 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		report, err := analyzeCreatorInterests(t.Context(), home, "bilibili", path, page.Works, func() bool { return b.interestAccountCurrent(home, a) })
		if err != nil || len(report.WorkIDs) != 1 || report.Recognized != 1 || report.Analysis != "## 合成创作兴趣" {
			t.Fatalf("wrong interest report: %+v %v", report, err)
		}
	}
	if calls != 1 {
		t.Fatalf("same interest evidence called the model %d times", calls)
	}
}

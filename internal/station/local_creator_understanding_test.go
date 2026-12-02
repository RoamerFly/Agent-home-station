package station

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
)

func TestCreatorUnderstandingUsesAllEvidenceAndReusesPerWorkCache(t *testing.T) {
	f := localChatFixture(t)
	chat := f.handler.chat
	account := creatorPlatformAccount{App: "douyin", Fish: "synthetic-fish", Owner: "synthetic-owner", ID: "synthetic-account"}
	work := creatorWorkContext{WorkID: "123", Title: "两只鲸", Description: "第一幕\n第二幕",
		Recognition: "结尾镜头中出现月亮", Audio: "00:01 终于到了"}
	modelCalls := 0
	allowed := true
	denied := errors.New("synthetic grant withdrawn")
	check := func() error {
		if !allowed {
			return denied
		}
		return nil
	}
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
			modelCalls++
			var input map[string]string
			if !strings.Contains(policy, "创作者视角") || !strings.Contains(policy, "可能的含义") ||
				len(history) != 1 || json.Unmarshal([]byte(history[0]["content"]), &input) != nil ||
				input["title"] != work.Title || input["description"] != work.Description ||
				input["visual_evidence"] != work.Recognition || input["audio_transcript"] != work.Audio ||
				input["owner_note"] != work.OwnerNote ||
				work.OwnerNote != "" && !strings.Contains(policy, "号主备注优先") {
				t.Fatalf("analysis omitted or mixed work evidence: %s", history)
			}
			return "月亮可能象征两只鲸终于抵达目的地。", nil
		}), nil
	}
	read := func(build bool) creatorWorkContext {
		t.Helper()
		got, err := chat.loadCreatorUnderstanding(t.Context(), account, work, build, check)
		if err != nil {
			t.Fatal(err)
		}
		if got.Recognition != work.Recognition || got.Audio != work.Audio {
			t.Fatalf("understanding replaced original evidence: %+v", got)
		}
		return got
	}
	if got := read(false); got.Understanding != "" || modelCalls != 0 {
		t.Fatalf("read-only request called model: %+v calls=%d", got, modelCalls)
	}
	first := read(true)
	if repeated := read(true); first.Understanding == "" || repeated.Understanding != first.Understanding || modelCalls != 1 {
		t.Fatalf("unchanged work was reanalyzed: %+v calls=%d", repeated, modelCalls)
	}
	work.Description = "修订简介\n第二幕"
	if read(false).Understanding != "" || modelCalls != 1 {
		t.Fatal("stale interpretation returned after description changed")
	}
	if read(true).Understanding == "" || modelCalls != 2 {
		t.Fatal("work was not reanalyzed after metadata changed")
	}
	work.OwnerNote = "结尾的月亮是两只鲸约好的路标。"
	if read(false).Understanding != "" || modelCalls != 2 {
		t.Fatal("changed owner note was ignored by read-only cache lookup")
	}
	if read(true).Understanding == "" || read(true).Understanding == "" || modelCalls != 3 {
		t.Fatal("owner note did not invalidate just the cached interpretation")
	}

	allowed = false
	if _, err := chat.loadCreatorUnderstanding(t.Context(), account, work, false, check); !errors.Is(err, denied) {
		t.Fatalf("revoked account could read its existing analysis: %v", err)
	}
}

func TestBiliWorkNotePersistsByAccountAndWork(t *testing.T) {
	data := t.TempDir()
	a := creatorPlatformAccount{App: "bilibili", Fish: "synthetic-fish", Owner: "synthetic-owner", ID: "123"}
	const id, note = "BV1GJ411x7h7", "小家伙指画面中的小肥鱼。\n塔菲负责讲故事。"
	if value, err := readBiliWorkNote(data, a, id); value != "" || err != nil {
		t.Fatalf("absent note returned %q: %v", value, err)
	}
	if err := writeBiliWorkNote(data, a, id, note); err != nil {
		t.Fatal(err)
	}
	if value, err := readBiliWorkNote(data, a, id); value != note || err != nil {
		t.Fatalf("saved note returned %q: %v", value, err)
	}
	other := a
	other.ID = "456"
	if value, err := readBiliWorkNote(data, other, id); value != "" || err != nil {
		t.Fatalf("another account obtained %q: %v", value, err)
	}
	if value, err := readBiliWorkNote(data, a, "BV1GJ411x7h8"); value != "" || err != nil {
		t.Fatalf("another work obtained %q: %v", value, err)
	}
	if err := writeBiliWorkNote(data, a, id, ""); err != nil {
		t.Fatal(err)
	}
	if value, err := readBiliWorkNote(data, a, id); value != "" || err != nil {
		t.Fatalf("cleared note returned %q: %v", value, err)
	}
}

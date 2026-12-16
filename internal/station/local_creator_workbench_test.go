package station

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/creatorledger"
)

func TestCreatorCommentReceiptKeepsFirstSeen(t *testing.T) {
	dir := t.TempDir()
	first := &biliWorkbench{dir: dir}
	known := map[string]any{"rpid_str": "12345"}
	if err := first.recordCreatorCommentReceipts(t.Context(), "42", "BV0000000001", map[string]any{"replies": []any{known}}); err != nil {
		t.Fatal(err)
	}
	afterRestart := &biliWorkbench{dir: dir}
	same := map[string]any{"rpid": "12345"}
	if err := afterRestart.recordCreatorCommentReceipts(t.Context(), "42", "BV0000000001", map[string]any{"replies": []any{same}}); err != nil {
		t.Fatal(err)
	}
	if known["first_observed_at"] == nil || known["first_observed_at"] != same["first_observed_at"] {
		t.Fatalf("first receipt was replaced across restart: %v %v", known, same)
	}
}

func TestCreatorReplyDraftsKeepVerifiedCommentIDs(t *testing.T) {
	allowed := map[string]bool{"9007199254740993": true}
	for _, raw := range []string{
		`[{"id":"9007199254740993","text":"  回复内容  "}]`,
		`{"items":[{"id":"9007199254740993","text":"  回复内容  "}]}`,
		`{"replies":[{"id":9007199254740993,"text":"  回复内容  "}]}`,
		`{"id":"9007199254740993","text":"  回复内容  "}`,
		"```JSON\n{\"items\":[{\"id\":\"9007199254740993\",\"text\":\"回复内容\"}]}\n```",
	} {
		result, err := parseCreatorReplyDrafts(raw, allowed)
		if err != nil || len(result) != 1 || result[0] != (creatorReplyDraft{ID: "9007199254740993", Text: "回复内容"}) {
			t.Fatalf("unexpected generated reply for %q: %v %v", raw, result, err)
		}
	}
	if result, err := parseCreatorReplyDrafts(`{"items":[]}`, allowed); err != nil || result == nil || len(result) != 0 {
		t.Fatalf("explicit silence lost: %+v %v", result, err)
	}
	allowed["456"] = true
	for _, raw := range []string{
		`[{"id":"999","text":"假目标"}]`,
		`[{"id":9007199254740992,"text":"舍入编号"}]`,
		`[{"id":"456","text":"一"},{"id":456,"text":"二"}]`,
		`[{"id":"456","text":"   "}]`,
		`{"items":null}`,
		`{"replies":[{"id":"456","text":"半条回复"}`,
		`{"items":[{"id":"456","id":"9007199254740993","text":"歧义编号"}]}`,
		`[{"id":"456","text":123}]`,
		`{"id":"456","text":"批量下无封装对象"}`,
	} {
		if _, err := parseCreatorReplyDrafts(raw, allowed); err == nil {
			t.Fatalf("unexpected reply draft accepted: %s", raw)
		}
	}
}

func TestCreatorReplyDraftCorrectsFormatOnce(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		wantCalls           int
		wantErr             error
	}{
		{"valid", `{"items":[{"id":"123","text":"合成回复"}]}`, "", 1, nil},
		{"plain-text", "合成模型直接回答喵。", `{"items":[{"id":"123","text":"合成回复"}]}`, 2, nil},
		{"wrong-target", `{"items":[{"id":"999","text":"假目标"}]}`, `{"items":[{"id":"123","text":"合成回复"}]}`, 2, nil},
		{"still-invalid", "合成模型直接回答喵。", `{"items":null}`, 2, errCreatorDraftFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := localChatFixture(t)
			calls := 0
			var original string
			fixture.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
				return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
					calls++
					if !strings.Contains(policy, `{"items":[`) {
						t.Fatal("missing JSON contract")
					}
					if calls == 1 {
						original = history[0]["content"]
						return tc.first, nil
					}
					if !strings.Contains(policy, "上次校验") || history[0]["content"] != original || strings.Contains(policy, tc.first) {
						t.Fatal("format retry changed evidence or included invalid output")
					}
					return tc.second, nil
				}), nil
			}
			drafts, err := generateCreatorReplies(t.Context(), fixture.handler.chat, creatorPlatformAccount{App: "bilibili"},
				creatorWorkContext{Title: "合成作品", Recognition: "合成画面"}, []creatorReplyTarget{{ID: "123", Text: "合成评论"}}, false)
			if calls != tc.wantCalls || !errors.Is(err, tc.wantErr) {
				t.Fatalf("unexpected draft outcome: calls=%d drafts=%v error=%v", calls, drafts, err)
			}
			if tc.wantErr == nil && (len(drafts) != 1 || drafts[0].ID != "123") {
				t.Fatal("wrong reply target", drafts)
			}
		})
	}
}

func TestCreatorBiliReplyIdentityComesFromAppPersona(t *testing.T) {
	f := localChatFixture(t)
	chat := f.handler.chat
	const persona = "# 测试应用角色\n自称合成助手，与片中小鲸鱼是朋友。"
	profile := localAppPersona{Persona: persona}
	store := localAppPersonaStore{dir: f.handler.home.dataDir}
	settings, err := chat.models.View()
	if err != nil || settings.Persona == "" {
		t.Fatalf("expected a workstation role: %v", err)
	}
	for _, include := range []bool{false, true} {
		profile.IncludeWorkstation = include
		profile, err = store.Save("bilibili", profile)
		if err != nil {
			t.Fatal(err)
		}
		chat.modelFactory = func() (companion.LanguageModel, error) {
			return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
				if !strings.Contains(policy, persona) ||
					strings.Contains(policy, settings.Persona) != include ||
					!strings.Contains(policy, "\n视频由当前 B 站账号") ||
					!strings.Contains(policy, "用应用人设里的自称直接回答") ||
					!strings.Contains(policy, "不能把作品角色的名字当作自己的别名") ||
					!strings.Contains(policy, "人设明确写出的关系就结束") ||
					!strings.Contains(policy, "不能改变回复者的身份") ||
					!strings.Contains(history[0]["content"], "你就是视频里的那只吗") {
					t.Fatalf("merged policy and evidence do not match include=%t", include)
				}
				return `{"items":[{"id":"123","text":"我是合成助手，片里的小鲸鱼是朋友。"}]}`, nil
			}), nil
		}
		_, err = generateCreatorReplies(t.Context(), chat, creatorPlatformAccount{App: "bilibili"},
			creatorWorkContext{Recognition: "一只小鲸鱼出现在画面里。"}, []creatorReplyTarget{{ID: "123", Text: "你就是视频里的那只吗"}}, true)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCreatorBiliExplicitIdentityUsesConfiguredNameWithoutModel(t *testing.T) {
	f := localChatFixture(t)
	chat := f.handler.chat
	const persona = "# 合成塔菲人设\n和小肥鱼是朋友。"
	if _, err := (localAppPersonaStore{dir: f.handler.home.dataDir}).Save("bilibili", localAppPersona{Persona: persona}); err != nil {
		t.Fatal(err)
	}
	target := creatorReplyTarget{ID: "123", Chain: []creatorCommentExcerpt{
		{ID: "101", Text: "片中是小肥鱼", Owner: true},
		{ID: "123", Text: "回复 @测试账号 :你是大肥鱼，还是塔菲喵"},
	}}
	chat.modelFactory = func() (companion.LanguageModel, error) {
		t.Fatal("an explicit identity choice with a verified name must not call the model")
		return nil, nil
	}
	drafts, err := generateCreatorReplies(t.Context(), chat, creatorPlatformAccount{App: "bilibili"},
		creatorWorkContext{Recognition: "剧情角色小肥鱼"}, []creatorReplyTarget{target}, true)
	if err != nil || len(drafts) != 1 || drafts[0] != (creatorReplyDraft{ID: "123", Text: "这里是合成塔菲。"}) {
		t.Fatalf("configured identity was not used: %v %v", drafts, err)
	}
	for _, other := range []string{"你是猫猫还是小肥鱼？", "说到你是塔菲还是小肥鱼这个梗", "这只小肥鱼也太可爱了"} {
		if got := biliReplyIdentityAnswer(persona, creatorReplyTarget{Text: other}); got != "" {
			t.Fatalf("unmatched comment received a fixed identity answer: %q: %q", other, got)
		}
	}
}

func TestCreatorManualDraftRetriesOnlyMissingComments(t *testing.T) {
	fixture := localChatFixture(t)
	for _, complete := range []bool{true, false} {
		calls := 0
		fixture.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
			return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
				calls++
				if !strings.Contains(policy, "为每条目标评论") || strings.Contains(policy, "无需回复的评论可省略") {
					t.Fatal("manual draft inherited optional automatic replies")
				}
				input := history[0]["content"]
				if calls == 1 && strings.Contains(input, "第一条") && strings.Contains(input, "第二条") {
					return `{"items":[{"id":"123","text":"第一条草稿"}]}`, nil
				}
				if calls != 2 || strings.Contains(input, "第一条") || !strings.Contains(input, "第二条") {
					t.Fatalf("retry must include only the missing target: %d %s", calls, input)
				}
				if complete {
					return `{"items":[{"id":"456","text":"第二条草稿"}]}`, nil
				}
				return `{"items":[]}`, nil
			}), nil
		}
		comments := []creatorReplyTarget{{ID: "123", Text: "第一条"}, {ID: "456", Text: "第二条"}}
		rows, err := generateCreatorReplies(t.Context(), fixture.handler.chat, creatorPlatformAccount{App: "bilibili"},
			creatorWorkContext{Title: "合成作品", Recognition: "合成画面"}, comments, true)
		if calls != 2 || len(rows) == 0 || rows[0].ID != "123" {
			t.Fatalf("first valid draft lost: %v %v", rows, err)
		}
		if complete && (err != nil || len(rows) != 2 || rows[1].ID != "456") ||
			!complete && (len(rows) != 1 || !errors.Is(err, errCreatorDraftIncomplete)) {
			t.Fatalf("unexpected generation result for complete=%t: %v %v", complete, rows, err)
		}
	}
}

func TestBiliReplyTargetIncludesOnlyRelevantThreadContext(t *testing.T) {
	row := func(id, parent, mid, author, text string) map[string]any {
		return map[string]any{"rpid": id, "parent": parent, "member": map[string]any{"mid": mid, "uname": author},
			"content": map[string]any{"message": text}}
	}
	root := row("100", "0", "601", "观众甲", "视频里的小肥鱼")
	first := row("200", "100", "602", "观众乙", "这只会一直陪着人吗")
	parent := row("300", "200", "123", "号主", "是呀")
	target := row("400", "300", "603", "观众丙", "我也喜欢这个小家伙")
	other := row("500", "100", "604", "其他人", "无关评论")
	children := []map[string]any{target, other, first, parent}
	result, err := biliCreatorReplyTarget("123", biliWorkbenchInput{Root: "100", Target: "400"}, root, children)
	if err != nil || result.ID != "400" || len(result.Chain) != 4 || result.Incomplete ||
		result.Chain[0].ID != "100" || result.Chain[1].ID != "200" || result.Chain[2].ID != "300" ||
		!result.Chain[2].Owner || result.Chain[3].Text != "我也喜欢这个小家伙" {
		t.Fatalf("unexpected target or thread evidence: %+v %v", result, err)
	}
	main, err := biliCreatorReplyTarget("123", biliWorkbenchInput{Root: "100", Target: "100"}, root, children)
	if err != nil || len(main.Chain) != 1 || main.Chain[0].Text != "视频里的小肥鱼" {
		t.Fatalf("unexpected root target: %+v %v", main, err)
	}
	parent["parent"] = "400"
	broken, err := biliCreatorReplyTarget("123", biliWorkbenchInput{Root: "100", Target: "400"}, root, children)
	if err != nil || !broken.Incomplete || len(broken.Chain) != 2 || broken.Chain[0].ID != "300" {
		t.Fatalf("cycle was not reported: %+v %v", broken, err)
	}
}

func TestBiliReplyMentionsPreserveNamesAndOwnerThroughRound(t *testing.T) {
	f := localChatFixture(t)
	ctx := t.Context()
	const mid, work = "123", "BV1GJ411x7h7"
	row := map[string]any{
		"rpid_str": "100",
		"content": map[string]any{
			"message":            "@你在干什么，快来看！ @塔菲 ＠好 朋友 @你在干什么 @未知昵称",
			"at_name_to_mid_str": map[string]any{"你在干什么": "9007199254740993", "你在": "99", "塔菲": mid, "未出现在正文": "45"},
			"at_name_to_mid":     map[string]any{"你在干什么": json.Number("9007199254740992")},
			"members":            []any{map[string]any{"uname": "好 朋友", "mid": json.Number("456")}},
		},
	}
	want := []creatorMention{
		{Name: "你在干什么", AccountID: "9007199254740993"},
		{Name: "塔菲", AccountID: mid, AccountOwner: true},
		{Name: "好 朋友", AccountID: "456"},
	}
	excerpt := biliReplyExcerpt(mid, row, 3500)
	if !reflect.DeepEqual(excerpt.Mentions, want) || !strings.Contains(excerpt.Text, "@你在干什么") {
		t.Fatalf("mention metadata or original comment lost: %+v", excerpt)
	}

	db, err := openCreatorLedger(ctx, f.handler.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	event := biliEvent(work, "100", "100", mid, row)
	if err := creatorledger.Collect(ctx, db, "scope", []creatorComment{event}, now); err != nil {
		t.Fatal(err)
	}
	round := creatorRound{ID: localCheckpointKey("creator-window-v1", "scope", work, "100")}
	if err := creatorledger.LoadComments(ctx, db, "scope", &round); err != nil || len(round.Comments) != 1 {
		t.Fatalf("could not reload stored comment: %+v %v", round, err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: mid}
	target, err := (&biliWorkbench{}).replyTargetForEvent(ctx, a, round.Comments[0], nil)
	if err != nil || len(target.Chain) != 1 || !reflect.DeepEqual(target.Chain[0].Mentions, want) {
		t.Fatalf("round lost comment mentions: %+v %v", target, err)
	}
	chat := f.handler.chat
	chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
			var request struct {
				Comments []creatorReplyTarget `json:"comments"`
			}
			if !strings.Contains(policy, "整个 name 当作一个昵称") ||
				json.Unmarshal([]byte(history[0]["content"]), &request) != nil ||
				len(request.Comments) != 1 || len(request.Comments[0].Chain) != 1 ||
				!reflect.DeepEqual(request.Comments[0].Chain[0].Mentions, want) {
				t.Fatalf("model request lost mention evidence: %v", history)
			}
			return `{"items":[{"id":"100","text":"测试回复"}]}`, nil
		}), nil
	}
	if _, err := generateCreatorReplies(ctx, chat, a, creatorWorkContext{Recognition: "测试画面"}, []creatorReplyTarget{target}, false); err != nil {
		t.Fatal(err)
	}
	if got := biliReplyIdentityAnswer("# 永雏塔菲人设", creatorReplyTarget{Chain: []creatorCommentExcerpt{
		{Text: "回复 @你在干什么 :你是大肥鱼还是塔菲？", Mentions: want[:1]},
	}}); got != "" {
		t.Fatalf("answered another user's identity question as the account owner: %q", got)
	}
}

func TestDouyinReplyContextMatchesMentionByOwnerUID(t *testing.T) {
	f := localChatFixture(t)
	const ownerUID = "900"
	owner := fmt.Sprintf("%x", sha256.Sum256([]byte(ownerUID)))
	root := stationbrowser.DouyinCommentRelation{CID: "100", AuthorUID: "901", ReplyID: "0", Text: "主评论"}
	parent := stationbrowser.DouyinCommentRelation{CID: "200", AuthorUID: ownerUID, ReplyID: root.CID, ReplyToReplyID: "199", Text: "号主发言"}
	child := stationbrowser.DouyinCommentRelation{CID: "300", AuthorUID: "901", AuthorName: "观众", ReplyID: root.CID, ReplyToReplyID: parent.CID,
		Text: "@你在干什么 快来看 @当前号主", Mentions: []stationbrowser.DouyinCommentMention{
			{Name: "你在干什么", UID: "9007199254740993"},
			{Name: "当前号主", UID: ownerUID},
		}}
	want := []creatorMention{{Name: "你在干什么"}, {Name: "当前号主", AccountOwner: true}}
	relation := localDouyinRoundRelationResult{targetRow: child, rootRow: &root, parentRow: &parent}
	for _, id := range []string{child.CID, "400"} {
		target := douyinCreatorReplyTarget(id, owner, relation)
		if len(target.Chain) != 3 || !target.Incomplete || target.Chain[0].ID != root.CID ||
			!target.Chain[1].Owner || !reflect.DeepEqual(target.Chain[2].Mentions, want) || target.ID != id {
			t.Fatalf("unexpected reply context: %+v", target)
		}
		f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
			return localModelFunc(func(_ context.Context, policy string, history []map[string]string) (string, error) {
				var request struct {
					Comments []creatorReplyTarget `json:"comments"`
				}
				if !strings.Contains(policy, "整个 name 当作一个昵称") ||
					json.Unmarshal([]byte(history[0]["content"]), &request) != nil ||
					len(request.Comments) != 1 || !reflect.DeepEqual(request.Comments[0], target) ||
					strings.Contains(history[0]["content"], "9007199254740993") {
					t.Fatalf("bad model input: %v", history)
				}
				return fmt.Sprintf(`{"items":[{"id":%q,"text":"测试回复"}]}`, id), nil
			}), nil
		}
		_, err := generateCreatorReplies(t.Context(), f.handler.chat, creatorPlatformAccount{App: "douyin", ID: owner},
			creatorWorkContext{Recognition: "测试画面"}, []creatorReplyTarget{target}, id == child.CID)
		if err != nil {
			t.Fatal(err)
		}
	}
}

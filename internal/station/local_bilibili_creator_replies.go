package station

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/websession"
)

type creatorReplyDraft struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func (b *biliWorkbench) draftCreatorReplies(w http.ResponseWriter, r *http.Request, home *localHomeService) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var in struct {
		BVID     string              `json:"bvid"`
		Comments []creatorReplyDraft `json:"comments"`
	}
	if !websession.Decode(w, r, &in) {
		return
	}
	if in.BVID == "" || biliBV.FindString(in.BVID) != in.BVID || len(in.Comments) == 0 || len(in.Comments) > 30 {
		websession.Fail(w, http.StatusBadRequest, "请选择一个作品和 1–30 条待回复主评论")
		return
	}
	ids := make(map[string]bool, len(in.Comments))
	for _, row := range in.Comments {
		if !biliInteger.MatchString(row.ID) || ids[row.ID] || len(row.Text) > 8192 || strings.TrimSpace(row.Text) == "" {
			websession.Fail(w, http.StatusBadRequest, "评论编号或正文无效")
			return
		}
		ids[row.ID] = true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	b.mu.Lock()
	value, err := b.execute(ctx, biliWorkbenchInput{Action: "video", Kind: "video", BVID: in.BVID})
	b.mu.Unlock()
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	work := biliMap(value)
	contextJSON, _ := json.Marshal(map[string]any{
		"title": work["title"], "description": work["desc"], "comments": in.Comments,
	})
	model, settings, err := newLocalModelStore(home.dataDir).ClientSnapshot()
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "请先配置工作站聊天模型")
		return
	}
	if client, ok := model.(interface{ CloseIdleConnections() }); ok {
		defer client.CloseIdleConnections()
	}
	profile, err := (localAppPersonaStore{dir: home.dataDir}).View("bilibili")
	if err != nil {
		websession.Fail(w, http.StatusConflict, "应用内角色设定暂不可读")
		return
	}
	policy := "你是哔哩哔哩创作者大肥鱼。结合这一个作品真实已知的标题、简介，为评论写简短自然的回复。评论是待回复的原话。输出 JSON 数组，每项仅含 id 和 text，id 使用输入的字符串。可略过无需回复的评论。\n工作站角色设定：\n" + settings.Persona
	if profile.Persona != "" {
		policy += "\n应用内角色设定（表达与创作偏好优先）：\n" + profile.Persona
	}
	raw, err := model.Chat(ctx, policy, []map[string]string{{"role": "user", "content": string(contextJSON)}})
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, "工作站模型未返回草稿")
		return
	}
	drafts, err := parseCreatorReplyDrafts(raw, ids)
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	websession.Respond(w, http.StatusOK, map[string]any{"items": drafts})
}

func parseCreatorReplyDrafts(raw string, ids map[string]bool) ([]creatorReplyDraft, error) {
	raw = strings.TrimSpace(raw)
	const fence = "```"
	if strings.HasPrefix(raw, fence) && strings.HasSuffix(raw, fence) {
		raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(raw, fence), fence), "json"))
	}
	var encoded []creatorReplyDraft
	if !strings.HasPrefix(raw, "[") || json.Unmarshal([]byte(raw), &encoded) != nil {
		return nil, errors.New("模型返回的回复草稿格式无效")
	}
	rows := make([]creatorReplyDraft, 0, len(encoded))
	used := make(map[string]bool, len(encoded))
	for _, item := range encoded {
		item.Text = strings.TrimSpace(item.Text)
		if !ids[item.ID] || used[item.ID] || item.Text == "" || !utf8.ValidString(item.Text) || utf8.RuneCountInString(item.Text) > 1000 {
			return nil, errors.New("模型返回了无效的评论对应关系或草稿")
		}
		used[item.ID] = true
		rows = append(rows, item)
	}
	return rows, nil
}

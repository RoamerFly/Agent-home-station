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
	cookie := b.cookie()
	b.mu.Unlock()
	nav, err := b.creatorAccount(ctx, cookie)
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	mid := biliString(nav["mid"])
	identity, err := home.applicationOwner()
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	if home.artifacts == nil || home.artifacts.chat == nil {
		websession.Fail(w, http.StatusServiceUnavailable, "工作站模型未就绪")
		return
	}
	a := creatorPlatformAccount{App: "bilibili", Fish: identity.FishID, Owner: identity.ID, ID: mid, Cookie: cookie}
	work, err := b.creatorReplyContext(ctx, home, a, in.BVID)
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	drafts, err := generateCreatorReplies(ctx, home.artifacts.chat, "bilibili", work, in.Comments)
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

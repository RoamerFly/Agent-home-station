package station

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/websession"
)

type creatorReplyDraft struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type creatorCommentExcerpt struct {
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
}

type creatorReplyTarget struct {
	ID     string                 `json:"id"`
	Text   string                 `json:"text"`
	Author string                 `json:"author,omitempty"`
	Parent *creatorCommentExcerpt `json:"parent,omitempty"`
	Root   *creatorCommentExcerpt `json:"thread_root,omitempty"`
}

func biliReplyExcerpt(row map[string]any) *creatorCommentExcerpt {
	text := creatorEvidenceText(biliString(biliMap(row["content"])["message"]), 1200)
	if text == "" {
		return nil
	}
	return &creatorCommentExcerpt{
		Author: creatorEvidenceText(biliString(biliMap(row["member"])["uname"]), 100),
		Text:   text,
	}
}

func biliCreatorReplyTarget(mid string, input biliWorkbenchInput, root map[string]any, children []map[string]any) (creatorReplyTarget, error) {
	row, _, err := biliCreatorCommentTarget(mid, input, root, children)
	if err != nil {
		return creatorReplyTarget{}, err
	}
	result := creatorReplyTarget{
		ID: input.Target, Text: creatorEvidenceText(biliString(biliMap(row["content"])["message"]), 3500),
		Author: creatorEvidenceText(biliString(biliMap(row["member"])["uname"]), 100),
	}
	if input.Target == input.Root {
		return result, nil
	}
	parentID := biliCommentID(row, "parent")
	if parentID == "" || parentID == "0" || parentID == input.Root {
		result.Parent = biliReplyExcerpt(root)
		return result, nil
	}
	result.Root = biliReplyExcerpt(root)
	for _, child := range children {
		if biliCommentID(child, "rpid") == parentID {
			result.Parent = biliReplyExcerpt(child)
			break
		}
	}
	return result, nil
}

func (b *biliWorkbench) draftCreatorReplies(w http.ResponseWriter, r *http.Request, home *localHomeService) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var in struct {
		BVID     string              `json:"bvid"`
		Account  string              `json:"account_mid"`
		Root     string              `json:"root"`
		Target   string              `json:"target"`
		Comments []creatorReplyDraft `json:"comments"`
	}
	if !websession.Decode(w, r, &in) {
		return
	}
	single := in.Root != "" || in.Target != ""
	if in.BVID == "" || biliBV.FindString(in.BVID) != in.BVID ||
		single && (!biliInteger.MatchString(in.Root) || !biliInteger.MatchString(in.Target) || len(in.Comments) != 0) ||
		!single && (len(in.Comments) == 0 || len(in.Comments) > 30) {
		websession.Fail(w, http.StatusBadRequest, "请选择作品和要回复的评论")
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
	if in.Account != "" && mid != in.Account {
		websession.Fail(w, http.StatusConflict, "B 站账号已变化")
		return
	}
	targets := make([]creatorReplyTarget, 0, len(in.Comments))
	for _, row := range in.Comments {
		targets = append(targets, creatorReplyTarget{ID: row.ID, Text: row.Text})
	}
	if single {
		target := biliWorkbenchInput{Kind: "video", BVID: in.BVID, Root: in.Root, Target: in.Target}
		content := biliOwnContent{OID: b.catalogWork(cookie, mid, in.BVID).aid, Type: "1"}
		if !biliInteger.MatchString(content.OID) {
			content, err = b.ownedContent(ctx, target, cookie, mid)
		}
		if err == nil {
			var root map[string]any
			var children []map[string]any
			root, children, err = b.creatorThread(ctx, cookie, content, target.Root)
			if err == nil {
				var replyTarget creatorReplyTarget
				replyTarget, err = biliCreatorReplyTarget(mid, target, root, children)
				if err == nil {
					targets = append(targets, replyTarget)
				}
			}
		}
		if err != nil {
			if biliCommentsClosed(err) {
				websession.Respond(w, http.StatusOK, map[string]any{"comments_closed": true})
				return
			}
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
	}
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
	chat := home.artifacts.chat
	interpretCtx, stopInterpretation := context.WithTimeout(ctx, 35*time.Second)
	work, _ = chat.loadCreatorUnderstanding(interpretCtx, a, work, true, func() error {
		if !b.interestAccountCurrent(home, a) {
			return errors.New("B 站账号已变化")
		}
		return ctx.Err()
	})
	stopInterpretation()
	if ctx.Err() != nil || !b.interestAccountCurrent(home, a) {
		websession.Fail(w, http.StatusConflict, "B 站账号或请求状态已变化")
		return
	}
	drafts, err := generateCreatorReplies(ctx, chat, "bilibili", work, targets)
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	websession.Respond(w, http.StatusOK, map[string]any{"items": drafts})
}

var (
	errCreatorDraftFormat  = errors.New("模型未返回可识别的评论草稿")
	errCreatorDraftMapping = errors.New("评论草稿与本次评论对应有误")
)

func parseCreatorReplyDrafts(raw string, ids map[string]bool) ([]creatorReplyDraft, error) {
	if !utf8.ValidString(raw) {
		return nil, errCreatorDraftFormat
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") && strings.HasSuffix(raw, "```") {
		header, body, ok := strings.Cut(raw, "\n")
		if ok && (strings.TrimSpace(header) == "```" || strings.EqualFold(strings.TrimSpace(header), "```json")) {
			raw = strings.TrimSpace(strings.TrimSuffix(body, "```"))
		}
	}
	value, err := strictjson.Decode([]byte(raw))
	if err != nil {
		return nil, errCreatorDraftFormat
	}
	encoded, ok := value.([]any)
	if object, isObject := value.(map[string]any); isObject {
		switch len(object) {
		case 1:
			encoded, ok = object["items"].([]any)
			if !ok {
				encoded, ok = object["replies"].([]any)
			}
		case 2:
			if len(ids) == 1 && object["id"] != nil && object["text"] != nil {
				encoded, ok = []any{object}, true
			}
		}
	}
	if !ok {
		return nil, errCreatorDraftFormat
	}
	if len(encoded) > len(ids) {
		return nil, errCreatorDraftMapping
	}
	rows := make([]creatorReplyDraft, 0, len(encoded))
	used := make(map[string]bool, len(encoded))
	for _, entry := range encoded {
		row, ok := entry.(map[string]any)
		if !ok {
			return nil, errCreatorDraftFormat
		}
		id := biliString(row["id"])
		text := strings.TrimSpace(biliString(row["text"]))
		if _, isText := row["text"].(string); len(row) != 2 || !isText {
			return nil, errCreatorDraftFormat
		}
		if !ids[id] || used[id] || text == "" || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 1000 {
			return nil, errCreatorDraftMapping
		}
		used[id] = true
		rows = append(rows, creatorReplyDraft{ID: id, Text: text})
	}
	return rows, nil
}

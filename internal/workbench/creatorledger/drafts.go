package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workbench/biliplatform"
)

type ReplyDraft struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type CommentExcerpt struct {
	ID               string    `json:"id,omitempty"`
	Author           string    `json:"author,omitempty"`
	Text             string    `json:"text"`
	Mentions         []Mention `json:"mentions,omitempty"`
	Owner            bool      `json:"account_owner,omitempty"`
	ImageURLs        []string  `json:"-"`
	ImageObservation string    `json:"image_observation,omitempty"`
}

type ReplyTarget struct {
	ID         string           `json:"id"`
	Text       string           `json:"text,omitempty"`
	Author     string           `json:"author,omitempty"`
	Chain      []CommentExcerpt `json:"comment_chain,omitempty"`
	Incomplete bool             `json:"chain_incomplete,omitempty"`
}

// Only answer explicit either-or identity questions whose choice can be
// verified against a named application persona.
var biliReplyIdentityQuestion = regexp.MustCompile(`(?:^|[:：]\s*)你是\s*([^，,、？?！!：:\s]{2,16}?)[，,、\s]*还是\s*([^，,、？?！!：:\s]{2,16}?)[呀啊呢吗嘛喵]?[？?！!。.\s]*$`)

func BiliIdentityAnswer(persona string, comment ReplyTarget) string {
	title, _, _ := strings.Cut(strings.TrimSpace(persona), "\n")
	title, named := strings.CutPrefix(title, "# ")
	name, recognized := strings.CutSuffix(strings.TrimSpace(title), "人设")
	name = strings.TrimSpace(name)
	if !named || !recognized || name == "" {
		return ""
	}
	text := comment.Text
	if len(comment.Chain) != 0 {
		target := comment.Chain[len(comment.Chain)-1]
		if slices.ContainsFunc(target.Mentions, func(mention Mention) bool { return !mention.AccountOwner }) {
			return ""
		}
		text = target.Text
	}
	options := biliReplyIdentityQuestion.FindStringSubmatch(strings.TrimSpace(text))
	if options == nil {
		return ""
	}
	matches := func(option string) bool {
		if name == option {
			return true
		}
		return utf8.RuneCountInString(option) >= 2 && strings.HasSuffix(name, option)
	}
	if matches(options[1]) == matches(options[2]) {
		return ""
	}
	return "这里是" + name + "。"
}

var (
	ErrDraftFormat  = errors.New("模型未返回可识别的评论草稿")
	ErrDraftMapping = errors.New("评论草稿与本次评论对应有误")
)

func ParseDrafts(raw string, ids map[string]bool) ([]ReplyDraft, error) {
	if !utf8.ValidString(raw) {
		return nil, ErrDraftFormat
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
		return nil, ErrDraftFormat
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
		return nil, ErrDraftFormat
	}
	if len(encoded) > len(ids) {
		return nil, ErrDraftMapping
	}
	rows := make([]ReplyDraft, 0, len(encoded))
	used := make(map[string]bool, len(encoded))
	for _, entry := range encoded {
		row, ok := entry.(map[string]any)
		if !ok {
			return nil, ErrDraftFormat
		}
		id := biliplatform.String(row["id"])
		text := strings.TrimSpace(biliplatform.String(row["text"]))
		if _, isText := row["text"].(string); len(row) != 2 || !isText {
			return nil, ErrDraftFormat
		}
		if !ids[id] || used[id] || text == "" || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 1000 {
			return nil, ErrDraftMapping
		}
		used[id] = true
		rows = append(rows, ReplyDraft{ID: id, Text: text})
	}
	return rows, nil
}

// PrepareDrafts persists one validated batch at a time. Already saved drafts
// survive interruptions and are never included in a later model request.
func PrepareDrafts(ctx context.Context, db *sql.DB, scope, round string, events []Comment, resolve func(Comment) (ReplyTarget, error), generate func([]ReplyTarget) ([]ReplyDraft, error)) error {
	for offset := 0; offset < len(events); offset += 30 {
		batch := events[offset:min(offset+30, len(events))]
		prompt := make([]ReplyTarget, 0, len(batch))
		for _, event := range batch {
			if event.Draft != "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			target, err := resolve(event)
			if err != nil {
				return err
			}
			if target.ID == "" {
				continue
			}
			if target.ID != event.ID {
				return ErrDraftMapping
			}
			prompt = append(prompt, target)
		}
		if len(prompt) == 0 {
			continue
		}
		generated, err := generate(prompt)
		if err != nil {
			return err
		}
		byID := make(map[string]string, len(prompt))
		for _, target := range prompt {
			byID[target.ID] = ""
		}
		for _, reply := range generated {
			if _, ok := byID[reply.ID]; !ok || byID[reply.ID] != "" || reply.Text == "" {
				return ErrDraftMapping
			}
			byID[reply.ID] = reply.Text
		}
		if err := persistDrafts(ctx, db, scope, round, batch, byID); err != nil {
			return err
		}
		for i := range batch {
			if text, ok := byID[batch[i].ID]; ok {
				batch[i].Draft = text
			}
		}
	}
	return nil
}

// A concurrent edit or withdrawal invalidates the entire model response.
func persistDrafts(ctx context.Context, db *sql.DB, scope, round string, batch []Comment, drafts map[string]string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, event := range batch {
		text, ok := drafts[event.ID]
		if !ok {
			continue
		}
		state := "queued"
		if text == "" {
			state = "skipped"
		}
		result, err := tx.ExecContext(ctx, `UPDATE event SET draft=?,reply_state=? WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued' AND draft='' AND operation=? AND root=? AND text=?
 AND EXISTS(SELECT 1 FROM round r WHERE r.id=event.round AND r.scope=event.scope AND r.state IN ('running','pending'))`, text, state, scope, round, event.Work, event.ID, event.Operation, event.Root, event.Text)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("评论任务已变化，请重新读取草稿")
		}
	}
	return tx.Commit()
}

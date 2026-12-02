package station

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/websession"
)

type creatorReplyDraft struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type creatorMention struct {
	Name         string `json:"name"`
	AccountID    string `json:"account_id,omitempty"`
	AccountOwner bool   `json:"account_owner"`
}

type creatorCommentExcerpt struct {
	ID               string           `json:"id,omitempty"`
	Author           string           `json:"author,omitempty"`
	Text             string           `json:"text"`
	Mentions         []creatorMention `json:"mentions,omitempty"`
	Owner            bool             `json:"account_owner,omitempty"`
	ImageURLs        []string         `json:"-"`
	ImageObservation string           `json:"image_observation,omitempty"`
}

type creatorReplyTarget struct {
	ID         string                  `json:"id"`
	Text       string                  `json:"text,omitempty"`
	Author     string                  `json:"author,omitempty"`
	Chain      []creatorCommentExcerpt `json:"comment_chain,omitempty"`
	Incomplete bool                    `json:"chain_incomplete,omitempty"`
}

// Only answer explicit either-or identity questions whose choice can be
// verified against a named application persona.
var biliReplyIdentityQuestion = regexp.MustCompile(`(?:^|[:：]\s*)你是\s*([^，,、？?！!：:\s]{2,16}?)[，,、\s]*还是\s*([^，,、？?！!：:\s]{2,16}?)[呀啊呢吗嘛喵]?[？?！!。.\s]*$`)

func biliReplyIdentityAnswer(persona string, comment creatorReplyTarget) string {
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
		if slices.ContainsFunc(target.Mentions, func(mention creatorMention) bool { return !mention.AccountOwner }) {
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

// Match the actual nickname spans using Bilibili's parsed mention metadata.
func biliCommentMentions(content map[string]any, text, owner string) []creatorMention {
	if !strings.ContainsAny(text, "@＠") {
		return nil
	}
	accounts := map[string]string{}
	add := func(name, id string) {
		if name != "" && biliInteger.MatchString(id) {
			if _, exists := accounts[name]; !exists {
				accounts[name] = id
			}
		}
	}
	for _, field := range []string{"at_name_to_mid_str", "at_name_to_mid"} {
		for name, id := range biliMap(content[field]) {
			add(name, biliString(id))
		}
	}
	members, _ := content["members"].([]any)
	for _, member := range members {
		row := biliMap(member)
		add(biliString(row["uname"]), biliCommentID(row, "mid"))
	}
	names := make([]string, 0, len(accounts))
	for name := range accounts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })

	var result []creatorMention
	seen := map[string]bool{}
	for offset := 0; offset < len(text); {
		start := strings.IndexAny(text[offset:], "@＠")
		if start < 0 {
			break
		}
		offset += start
		_, width := utf8.DecodeRuneInString(text[offset:])
		offset += width
		for _, name := range names {
			tail, found := strings.CutPrefix(text[offset:], name)
			if !found {
				continue
			}
			next, _ := utf8.DecodeRuneInString(tail)
			if tail != "" && !unicode.IsSpace(next) && !unicode.IsPunct(next) && !unicode.IsSymbol(next) {
				continue
			}
			if !seen[name] {
				id := accounts[name]
				result = append(result, creatorMention{Name: name, AccountID: id, AccountOwner: id == owner})
				seen[name] = true
			}
			offset += len(name)
			break
		}
	}
	return result
}

func biliReplyExcerpt(mid string, row map[string]any, limit int) creatorCommentExcerpt {
	content := biliMap(row["content"])
	text := creatorEvidenceText(biliString(content["message"]), limit)
	return creatorCommentExcerpt{
		ID:        biliCommentID(row, "rpid"),
		Author:    creatorEvidenceText(biliString(biliMap(row["member"])["uname"]), 100),
		Text:      text,
		Mentions:  biliCommentMentions(content, text, mid),
		Owner:     biliCommentAuthor(row) == mid,
		ImageURLs: biliCommentImageURLs(biliMap(row["content"])),
	}
}

func biliCreatorReplyTarget(mid string, input biliWorkbenchInput, root map[string]any, children []map[string]any) (creatorReplyTarget, error) {
	row, _, err := biliCreatorCommentTarget(mid, input, root, children)
	if err != nil {
		return creatorReplyTarget{}, err
	}
	result := creatorReplyTarget{ID: input.Target, Chain: []creatorCommentExcerpt{biliReplyExcerpt(mid, row, 3500)}}
	if input.Target == input.Root {
		return result, nil
	}

	byID := make(map[string]map[string]any, len(children)+1)
	for _, child := range children {
		byID[biliCommentID(child, "rpid")] = child
	}
	byID[input.Root] = root
	seen := map[string]bool{input.Target: true}
	for parent := biliCommentID(row, "parent"); ; parent = biliCommentID(row, "parent") {
		if biliParentIsRoot(parent, input.Root) {
			parent = input.Root
		}
		row = byID[parent]
		if row == nil || seen[parent] {
			result.Incomplete = true
			break
		}
		seen[parent] = true
		result.Chain = append(result.Chain, biliReplyExcerpt(mid, row, 1200))
		if parent == input.Root {
			break
		}
	}
	slices.Reverse(result.Chain)
	return result, nil
}

var errBiliReplyAlreadyAccepted = errors.New("该评论已回复")

type biliReplyThread struct {
	root     map[string]any
	children []map[string]any
}

func (b *biliWorkbench) replyTargetForEvent(ctx context.Context, a creatorPlatformAccount, event creatorComment,
	threads map[string]biliReplyThread) (creatorReplyTarget, error) {
	if event.Root == "" || event.Root == event.ID {
		return creatorReplyTarget{ID: event.ID, Chain: []creatorCommentExcerpt{{
			ID: event.ID, Author: creatorEvidenceText(event.Author, 100), Text: creatorEvidenceText(event.Text, 3500), ImageURLs: event.Images, Mentions: event.Mentions,
		}}}, nil
	}

	in := biliWorkbenchInput{Action: "reply", Kind: "video", BVID: event.Work, Root: event.Root, Target: event.ID, expectedMID: a.ID}
	thread, ok := threads[event.Root]
	if !ok {
		work := biliOwnContent{OID: b.catalogWork(a.Cookie, a.ID, event.Work).aid, Type: "1"}
		if !biliInteger.MatchString(work.OID) {
			var err error
			work, err = b.ownedContent(ctx, in, a.Cookie, a.ID)
			if err != nil {
				return creatorReplyTarget{}, err
			}
		}
		var err error
		thread.root, thread.children, err = b.creatorThread(ctx, a.Cookie, work, in.Root)
		if err != nil {
			return creatorReplyTarget{}, err
		}
		threads[event.Root] = thread
	}
	_, answered, err := biliCreatorCommentTarget(a.ID, in, thread.root, thread.children)
	if err != nil {
		return creatorReplyTarget{}, err
	}
	if answered {
		return creatorReplyTarget{}, errBiliReplyAlreadyAccepted
	}
	return biliCreatorReplyTarget(a.ID, in, thread.root, thread.children)
}

func (b *biliWorkbench) draftCreatorReplies(w http.ResponseWriter, r *http.Request, home *localHomeService) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var in struct {
		BVID     string              `json:"bvid"`
		Account  string              `json:"account_mid"`
		Root     string              `json:"root"`
		Target   string              `json:"target"`
		Review   bool                `json:"review"`
		Comments []creatorReplyDraft `json:"comments"`
	}
	if !websession.Decode(w, r, &in) {
		return
	}
	single := in.Root != "" || in.Target != ""
	if in.BVID == "" || biliBV.FindString(in.BVID) != in.BVID ||
		single && (!biliInteger.MatchString(in.Root) || !biliInteger.MatchString(in.Target) || len(in.Comments) != 0) ||
		!single && (in.Review || len(in.Comments) == 0 || len(in.Comments) > 30) {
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
		targets = append(targets, creatorReplyTarget{ID: row.ID, Chain: []creatorCommentExcerpt{{Text: creatorEvidenceText(row.Text, 3500)}}})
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
			if err == nil && in.Review {
				target.Action, target.expectedMID = "reply", mid
				var answered bool
				_, answered, err = biliCreatorCommentTarget(mid, target, root, children)
				if answered {
					websession.Fail(w, http.StatusConflict, errBiliReplyAlreadyAccepted.Error())
					return
				}
			}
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
	if in.Review {
		a.Scope = localCheckpointKey("creator-automation-v1", a.Fish, a.Owner, a.App, a.ID)
		db, err := openCreatorLedger(ctx, home.dataDir)
		if err != nil {
			websession.Fail(w, 503, "待审评论暂不可读")
			return
		}
		defer db.Close()
		var exists bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM event
 WHERE scope=? AND work=? AND root=? AND id=? AND reply_state='review')`, a.Scope, in.BVID, in.Root, in.Target).Scan(&exists)
		if err != nil || !exists {
			websession.Fail(w, 409, "此评论已离开待审列表，请刷新")
			return
		}
		b.respondBiliDrafts(w, ctx, home, a, in.BVID, targets, func(drafts []creatorReplyDraft) error {
			if len(drafts) == 0 {
				return nil
			}
			if !b.interestAccountCurrent(home, a) {
				return errors.New("B 站账号已变化")
			}
			res, err := db.ExecContext(ctx, `UPDATE event SET draft=? WHERE scope=? AND work=? AND root=? AND id=? AND reply_state='review'`,
				drafts[0].Text, a.Scope, in.BVID, in.Root, in.Target)
			if err != nil {
				return errors.New("无法保存重新生成的草稿")
			}
			if count, err := res.RowsAffected(); err != nil || count != 1 {
				return errors.New("此评论已离开待审列表，请刷新")
			}
			return nil
		})
		return
	}
	b.respondBiliDrafts(w, ctx, home, a, in.BVID, targets, nil)
}

func (b *biliWorkbench) respondBiliDrafts(w http.ResponseWriter, ctx context.Context, home *localHomeService, a creatorPlatformAccount, workID string,
	targets []creatorReplyTarget, save func([]creatorReplyDraft) error) {
	work, err := b.creatorReplyContext(ctx, home, a, workID)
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
	drafts, err := generateCreatorReplies(ctx, chat, a, work, targets, true)
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if save != nil {
		if err := save(drafts); err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	websession.Respond(w, http.StatusOK, map[string]any{"items": drafts})
}

var (
	errCreatorDraftFormat     = errors.New("模型未返回可识别的评论草稿")
	errCreatorDraftMapping    = errors.New("评论草稿与本次评论对应有误")
	errCreatorDraftIncomplete = errors.New("评论草稿未全部生成")
	errCreatorCommentImages   = errors.New("评论图片或动图暂未识别")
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

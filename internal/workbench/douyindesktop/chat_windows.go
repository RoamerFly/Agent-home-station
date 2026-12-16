package douyindesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"wechat-bot/internal/mcptools"
)

// The desktop supplies a login revision, never a private creator ID.
// Plain chat also works before login, with a separate guest transcript.
func (l *Library) ChatOwner(login string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.life.Err() != nil || l.win != nil || l.session.Revision != login {
		return "", errSession
	}
	return l.session.Account, nil
}

func (l *Library) ChatAccount(owner, login string) bool {
	active, e := l.ChatOwner(login)
	return e == nil && active == owner
}

func (l *Library) ChatTools() []mcptools.Tool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session.Account == "" || l.win != nil {
		return nil
	}
	const page = `"page":{"type":"integer","minimum":1,"default":1},"page_size":{"type":"integer","minimum":1,"default":20},"start":{"type":"integer","minimum":0,"description":"同页续读使用 next_start"}`
	tools := []mcptools.Tool{{Name: "douyin_works", Description: "分页读取当前账号已同步的本人公开视频和图文。complete 表示本机快照是否已读完平台列表。", InputSchema: json.RawMessage(`{"type":"object","properties":{` + page + `},"additionalProperties":false}`)}}
	if l.session.Comments {
		tools = append(tools, mcptools.Tool{Name: "douyin_comments", Description: "查询本机抖音作品的主评论。传主评论编号 root 获取该楼回复。编号取自查询结果，保持字符串。complete 为 false 或 not_synced 时只代表本机已有数据。", InputSchema: json.RawMessage(`{"type":"object","properties":{"work_id":{"type":"string","pattern":"^[1-9][0-9]{0,19}$"},"root":{"type":"string","pattern":"^[1-9][0-9]{0,19}$"},` + page + `},"required":["work_id"],"additionalProperties":false}`)})
	}
	return tools
}

type chatArgs struct {
	Page  int    `json:"page"`
	Size  int    `json:"page_size"`
	Start int    `json:"start"`
	Work  string `json:"work_id"`
	Root  string `json:"root"`
}

var errTool = errors.New("仅可查询当前账号授权的抖音本机作品和评论，请核对工具名称、编号及分页参数")

func (l *Library) ChatRead(ctx context.Context, owner, login, name string, raw json.RawMessage) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.life.Err() != nil || l.win != nil || owner == "" || l.session.Account != owner || l.session.Revision != login {
		return "", errSession
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	args := chatArgs{Page: 1, Size: 20}
	raw = bytes.TrimSpace(raw)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) == 0 || raw[0] != '{' || d.Decode(&args) != nil || d.Decode(new(any)) != io.EOF || args.Page < 1 || args.Size < 1 || args.Start < 0 {
		return "", errTool
	}
	var c catalog
	if e := l.read(cacheName(owner), &c); e != nil {
		return "", e
	}
	out := map[string]any{"local": true, "page": args.Page, "page_size": args.Size, "start": args.Start}
	switch name {
	case "douyin_works":
		if args.Work != "" || args.Root != "" {
			return "", errTool
		}
		out["complete"] = c.Complete
		out["not_synced"] = len(c.Keys) == 0
		type summary struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Published   string `json:"published_at"`
			Kind        string `json:"media_type"`
		}
		works := make([]summary, 0, len(c.Works))
		for _, w := range c.Works {
			works = append(works, summary{w.ID, w.Title, w.Description, w.Published, w.Kind})
		}
		return chatPage(ctx, args, out, works)
	case "douyin_comments":
		if !l.session.Comments || !numeric.MatchString(args.Work) || args.Root != "" && !numeric.MatchString(args.Root) {
			return "", errTool
		}
		for _, w := range c.Works {
			if w.ID != args.Work || w.Kind == "unknown" {
				continue
			}
			out["work_id"] = args.Work
			if args.Root != "" {
				parent, e := l.cachedComment(args.Work, "", args.Root)
				if e != nil {
					return "", e
				}
				if !parent.HasReplies {
					return "", errTool
				}
				parent.Proof, parent.Receipt = "", nil
				out["root"] = parent
			}
			var t thread
			if e := l.read(l.threadName(args.Work, args.Root), &t); e != nil {
				return "", e
			}
			// Only follow the reachable cursor chain, in platform order.
			var rows []comment
			out["complete"] = false
			for key, n := "", 0; ; n++ {
				if e := ctx.Err(); e != nil {
					return "", e
				}
				p, ok := t.Pages[key]
				if !ok {
					out["not_synced"] = n == 0
					break
				}
				if n >= len(t.Pages) {
					return "", errPage
				}
				if n == 0 {
					out["synced_at"] = p.Synced
				}
				for _, row := range p.Items {
					row.Proof, row.Receipt = "", nil
					rows = append(rows, row)
				}
				if p.Complete {
					out["complete"] = true
					break
				}
				if p.Next == "" {
					return "", errPage
				}
				key = p.Next
			}
			return chatPage(ctx, args, out, rows)
		}
	}
	return "", errTool
}

// Keep explicit page sizes. A long tool message continues on the same page.
func chatPage[T any](ctx context.Context, q chatArgs, out map[string]any, rows []T) (string, error) {
	total := len(rows)
	first := total
	if q.Page-1 <= total/q.Size {
		first = (q.Page - 1) * q.Size
	}
	count := min(total-first, q.Size)
	if q.Start > count {
		return "", errTool
	}
	out["total"] = total
	header, _ := json.Marshal(out)
	used := len(header)
	items := []json.RawMessage{}
	for i := q.Start; i < count; i++ {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		b, _ := json.Marshal(rows[first+i])
		if used+len(b) > 32<<10 {
			if i == q.Start {
				return "", errors.New("单条记录超出模型工具消息容量，请在作品与发布查看原文")
			}
			out["next_start"] = i
			break
		}
		items = append(items, b)
		used += len(b) + 1
	}
	if len(items) == count-q.Start && first+count < total {
		out["next_page"] = q.Page + 1
	}
	out["items"], out["returned"] = items, len(items)
	b, _ := json.Marshal(out)
	return string(b), ctx.Err()
}

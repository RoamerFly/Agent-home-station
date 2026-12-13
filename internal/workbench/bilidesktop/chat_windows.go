package bilidesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"

	"wechat-bot/internal/mcptools"
)

func (l *Library) ChatAccount(mid, login string) bool {
	a, err := l.session()
	return err == nil && a.MID == mid && a.Revision == login
}

// Only local reads are exposed. No credentials, account selector, platform
// refresh, media tickets or owner notes are part of the model contract.
func (l *Library) ChatTools() []mcptools.Tool {
	const page = `"page":{"type":"integer","minimum":1,"default":1},"page_size":{"type":"integer","minimum":1,"default":20},"start":{"type":"integer","minimum":0,"description":"单页结果过长时用 next_start 在该页内续读"}`
	return []mcptools.Tool{
		{Name: "bilibili_videos", Description: "分页读取已登录账号在本机同步的本人视频、标题、简介和发布时间。没有同步时请用户在作品与发布刷新作品。", InputSchema: json.RawMessage(`{"type":"object","properties":{` + page + `},"additionalProperties":false}`)},
		{Name: "bilibili_comments", Description: "读取本机本人视频的评论快照。省略 root 取主评论，传主评论编号 root 取该楼的回复链。缺少快照请用户刷新评论。", InputSchema: json.RawMessage(`{"type":"object","properties":{"bvid":{"type":"string","pattern":"^BV[A-Za-z0-9]{10}$"},"root":{"type":"string","pattern":"^[1-9][0-9]*$"},"sort":{"type":"string","enum":["time","hot"]},` + page + `},"required":["bvid"],"additionalProperties":false}`)},
	}
}

type chatArgs struct {
	Page  int    `json:"page"`
	Size  int    `json:"page_size"`
	Start int    `json:"start"`
	ID    string `json:"bvid"`
	Root  string `json:"root"`
	Sort  string `json:"sort"`
}

var chatVideo = regexp.MustCompile("^BV[A-Za-z0-9]{10}$")
var errTool = errors.New("仅可按工具定义查询当前账号本机视频和评论，请核对名称、编号和分页参数")

func lenImageURLs(c map[string]any) int { v, _ := c["image_urls"].([]string); return len(v) }
func publicComment(row map[string]any) map[string]any {
	c := pictureContent(row)
	return map[string]any{"has_image": c["image_urls"] != nil && lenImageURLs(c) > 0 || c["invalid_image"] == true || c["missing_image"] == true, "id": id(row, "rpid"), "root": id(row, "root"), "parent": id(row, "parent"), "author": object(row["member"])["uname"], "text": object(row["content"])["message"], "likes": row["like"], "reply_count": row["rcount"], "time": row["ctime"]}
}

func (l *Library) ChatRead(ctx context.Context, mid, login, name string, raw json.RawMessage) (string, error) {
	if mid == "" || !l.ChatAccount(mid, login) {
		return "", errChanged
	}
	args := chatArgs{Page: 1, Size: 20}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) == 0 || raw[0] != '{' || d.Decode(&args) != nil || d.Decode(new(any)) != io.EOF || args.Page < 1 || args.Size < 1 || args.Start < 0 {
		return "", errTool
	}
	q := query{MID: mid, Revision: login, Cache: "local", Kind: "video", Page: args.Page, Size: args.Size, Work: args.ID, Root: args.Root, Sort: args.Sort}
	switch name {
	case "bilibili_videos":
		if args.ID != "" || args.Root != "" || args.Sort != "" {
			return "", errTool
		}
		q.Action = "works"
	case "bilibili_comments":
		if !chatVideo.MatchString(args.ID) {
			return "", errTool
		}
		q.Action = "comments"
		if args.Root != "" {
			q.Action = "thread"
		}
	default:
		return "", errTool
	}
	value, err := l.execute(ctx, q)
	if err != nil {
		return "", err
	}
	data := value.(map[string]any)
	out := map[string]any{"local": true, "synced_at": data["synced_at"], "page": args.Page, "page_size": args.Size, "start": args.Start}
	if data["not_synced"] == true {
		out["not_synced"] = true
	}
	if data["comments_closed"] == true {
		out["comments_closed"] = true
	}
	var total, n int
	var entry func(int) any
	if q.Action == "works" {
		works := data["items"].([]work)
		total = len(works)
		first := total
		if args.Page-1 <= total/args.Size {
			first = (args.Page - 1) * args.Size
		}
		n = min(args.Size, total-first)
		entry = func(i int) any {
			w := works[first+i]
			return map[string]string{"bvid": w.ID, "title": w.Title, "description": w.Text, "published": w.Published}
		}
	} else {
		out["bvid"] = args.ID
		if args.Root != "" {
			if root, ok := data["root"].(map[string]any); ok {
				out["root"] = publicComment(root)
			} else {
				out["root_missing"] = true
			}
		}
		page, _ := data["page"].(map[string]int)
		total = page["count"]
		rows, _ := data["replies"].([]map[string]any)
		n = len(rows)
		entry = func(i int) any { return publicComment(rows[i]) }
	}
	if args.Start > n {
		return "", errTool
	}
	out["total"] = total
	if total > 0 && args.Page <= (total-1)/args.Size {
		out["next_page"] = args.Page + 1
	}
	items := []json.RawMessage{}
	header, _ := json.Marshal(out)
	used := len(header)
	for i := args.Start; i < n; i++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		b, _ := json.Marshal(entry(i))
		// Leave room for the function transcript and the next model decision.
		if used+len(b) > 32<<10 {
			if i == args.Start {
				return "", errors.New("单条记录超出模型工具消息容量，请在作品与发布中查看原文")
			}
			out["next_start"] = i
			break
		}
		items = append(items, b)
		used += len(b) + 1
	}
	out["items"], out["returned"] = items, len(items)
	outBytes, _ := json.Marshal(out)
	if !l.ChatAccount(mid, login) {
		return "", errChanged
	}
	return string(outBytes), nil
}

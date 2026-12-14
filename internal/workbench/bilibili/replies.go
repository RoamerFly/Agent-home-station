package bilibili

import (
	"errors"
	"strings"
)

var (
	ErrMissing = errors.New("目标回复不在该评论楼层")
	ErrParent  = errors.New("该回复没有指向本账号的直接子评论")
)

func Author(row map[string]any) string {
	if mid := id(row, "mid"); mid != "" {
		return mid
	}
	member, _ := row["member"].(map[string]any)
	return id(member, "mid")
}

// ReplyIndex resolves parents independently of the platform's row order.
type ReplyIndex struct {
	root, mid string
	rows      map[string]map[string]any
	replies   map[string][]map[string]any
	complete  bool
}

func IndexReplies(mid string, root map[string]any, children []map[string]any) ReplyIndex {
	rootID := id(root, "rpid")
	x := ReplyIndex{root: rootID, mid: mid, rows: map[string]map[string]any{rootID: root}, replies: map[string][]map[string]any{}, complete: positiveID.MatchString(Author(root))}
	for _, child := range children {
		rid := id(child, "rpid")
		x.rows[rid] = child
		if !positiveID.MatchString(Author(child)) {
			x.complete = false
		}
		if Author(child) == mid {
			parent := x.parent(child)
			x.replies[parent] = append(x.replies[parent], child)
		}
	}
	return x
}
func (x ReplyIndex) parent(row map[string]any) string {
	p := id(row, "parent")
	if p == "" || p == "0" {
		return x.root
	}
	return p
}
func (x ReplyIndex) Complete() bool           { return x.complete }
func (x ReplyIndex) Own(id string) bool       { return Author(x.rows[id]) == x.mid }
func (x ReplyIndex) Answered(id string) bool  { return len(x.replies[id]) > 0 }
func (x ReplyIndex) Addressed(id string) bool { return id == x.root || x.Own(x.parent(x.rows[id])) }
func (x ReplyIndex) CanReply(id string) bool {
	return x.complete && x.rows[id] != nil && !x.Own(id) && x.Addressed(id) && !x.Answered(id)
}

// Ancestors returns the parent chain nearest first. A missing parent or
// cycle is reported without pulling unrelated comments into the prompt.
func (x ReplyIndex) Ancestors(id string) ([]map[string]any, bool) {
	var rows []map[string]any
	seen := map[string]bool{id: true}
	for id != x.root {
		id = x.parent(x.rows[id])
		if seen[id] || x.rows[id] == nil {
			return rows, false
		}
		seen[id] = true
		rows = append(rows, x.rows[id])
	}
	return rows, true
}

// Explicit manual replies can address another verified participant. Only
// an identical reply is a duplicate for a manual action.
func (x ReplyIndex) Target(id string, reply, automatic bool, message string) (map[string]any, bool, error) {
	if id == "" {
		id = x.root
	}
	row := x.rows[id]
	if row == nil {
		return nil, false, ErrMissing
	}
	if id != x.root && (x.parent(row) == id || reply && automatic && !x.Addressed(id)) {
		return nil, false, ErrParent
	}
	if !positiveID.MatchString(Author(row)) || automatic && x.Own(id) {
		return nil, false, errors.New("目标评论作者不可核对或为本账号")
	}
	if reply {
		if !x.Complete() {
			return nil, false, errors.New("楼层作者信息不完整，请刷新评论后再回复")
		}
		for _, child := range x.replies[id] {
			if automatic || strings.TrimSpace(nested(child, "content", "message")) == strings.TrimSpace(message) {
				return row, true, nil
			}
		}
	}
	return row, false, nil
}

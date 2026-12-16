// Package bilibili owns comment browsing for both the legacy station adapter
// and the independent workbench. It has no platform, storage or login dependency.
package bilibili

import (
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"sort"
	"strconv"
)

type Snapshot struct {
	Checked                 int64
	Closed                  bool
	Roots                   []map[string]any
	Threads                 map[string][]map[string]any
	Deleted, Liked, Unliked map[string]bool
}

// VisitCommentIDs includes historical IDs even when no longer eligible
// for interaction. It confers no reply or like permission.
func (s Snapshot) VisitCommentIDs(add func(string)) {
	for _, row := range s.Roots {
		add(id(row, "rpid"))
	}
	for _, thread := range s.Threads {
		for _, row := range thread {
			add(id(row, "rpid"))
		}
	}
}

// CommentRoot resolves only visible rows still reachable from the current snapshot.
func (s Snapshot) CommentRoot(target string) string {
	if s.Closed || !positiveID.MatchString(target) || s.Deleted[target] {
		return ""
	}
	for _, r := range s.Roots {
		root := id(r, "rpid")
		if !positiveID.MatchString(root) || s.Deleted[root] {
			continue
		}
		if root == target {
			return root
		}
		for _, child := range s.Threads[root] {
			if id(child, "rpid") == target && id(child, "root") == root {
				return root
			}
		}
	}
	return ""
}

type Query struct {
	Root, Sort     string
	Page, PageSize int
}

var positiveID = regexp.MustCompile("^[1-9][0-9]*$")

func (q Query) Validate() error {
	if q.Page < 1 || q.PageSize < 1 || q.Root != "" && !positiveID.MatchString(q.Root) || q.Sort != "" && q.Sort != "hot" && q.Sort != "time" {
		return errors.New("楼层、排序、页码或每页条数无效")
	}
	return nil
}

func field(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case json.Number:
		return n.String()
	case int:
		return strconv.Itoa(n)
	case int64:
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func number(v any) int64 {
	n, _ := strconv.ParseInt(field(v), 10, 64)
	return n
}

func id(row map[string]any, key string) string {
	if v := field(row[key+"_str"]); v != "" {
		return v
	}
	return field(row[key])
}

func (s Snapshot) visible(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		rid := id(row, "rpid")
		if s.Deleted[rid] {
			continue
		}
		liked := field(row["action"]) == "1"
		if !liked && s.Liked[rid] && !s.Unliked[rid] {
			row = maps.Clone(row)
			row["action"], row["like"] = "1", int(number(row["like"]))+1
		} else if liked && s.Unliked[rid] {
			row = maps.Clone(row)
			row["action"], row["like"] = "0", max(0, int(number(row["like"]))-1)
		}
		out = append(out, row)
	}
	return out
}

// Page preserves the station wire format and the original order within a thread.
func (s Snapshot) Page(q Query, recent []map[string]any) (map[string]any, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	out := map[string]any{"synced_at": s.Checked, "not_synced": s.Checked == 0, "comments_closed": s.Closed}
	if s.Closed {
		return out, nil
	}
	rows := s.visible(s.Roots)
	if q.Root != "" {
		for _, row := range rows {
			if id(row, "rpid") == q.Root {
				out["root"] = row
				break
			}
		}
		rows = []map[string]any{}
		if !s.Deleted[q.Root] {
			rows = s.visible(s.Threads[q.Root])
			if q.Page == 1 {
				out["local_replies"] = s.visible(recent)
			}
		}
	} else {
		sort.SliceStable(rows, func(i, j int) bool {
			if q.Sort == "hot" && number(rows[i]["like"]) != number(rows[j]["like"]) {
				return number(rows[i]["like"]) > number(rows[j]["like"])
			}
			return number(rows[i]["ctime"]) > number(rows[j]["ctime"])
		})
	}
	first := len(rows)
	if q.Page-1 <= len(rows)/q.PageSize {
		first = (q.Page - 1) * q.PageSize
	}
	end := first + min(len(rows)-first, q.PageSize)
	page := map[string]int{"count": len(rows), "number": q.Page, "size": q.PageSize}
	if end < len(rows) {
		page["next_page"] = q.Page + 1
	}
	out["replies"], out["page"] = rows[first:end], page
	return out, nil
}

package bilibili

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
)

// OfflineComments intentionally omits session, account, media, links and drafts.
// A non-empty root identifies a reply, immediately or indirectly under that root.
type OfflineComments struct {
	Version     int       `json:"version"`
	Application string    `json:"application"`
	BVID        string    `json:"bvid"`
	SyncedAt    int64     `json:"synced_at"`
	Closed      bool      `json:"comments_closed"`
	Comments    []Comment `json:"comments"`
}

type Comment struct {
	ID      string `json:"id"`
	Root    string `json:"root,omitempty"`
	Parent  string `json:"parent,omitempty"`
	Author  string `json:"author"`
	Message string `json:"message"`
	Time    int64  `json:"time"`
	Likes   int64  `json:"likes"`
	Liked   bool   `json:"liked"`
}

var validWork = regexp.MustCompile("^BV[A-Za-z0-9]{10}$")
var invalid = errors.New("请使用工作站导出的有效 B 站离线评论文件（版本 1）")

func nested(row map[string]any, key, name string) string {
	switch obj := row[key].(type) {
	case map[string]any:
		return field(obj[name])
	case map[string]string:
		return obj[name]
	}
	return ""
}

func (s Snapshot) Export(bvid string) (OfflineComments, error) {
	file := OfflineComments{Version: 1, Application: "bilibili", BVID: bvid, SyncedAt: s.Checked, Closed: s.Closed, Comments: []Comment{}}
	appendRow := func(row map[string]any, root string) {
		parent := id(row, "parent")
		if parent == "0" {
			parent = ""
		}
		message := nested(row, "content", "message")
		if c, ok := row["content"].(map[string]any); ok && (c["image_sources"] != nil || c["invalid_image"] == true) {
			message += "[离线文件未包含评论图片]"
		}
		file.Comments = append(file.Comments, Comment{
			ID: id(row, "rpid"), Root: root, Parent: parent,
			Author: nested(row, "member", "uname"), Message: message,
			Time: number(row["ctime"]), Likes: number(row["like"]), Liked: field(row["action"]) == "1",
		})
	}
	if !s.Closed {
		for _, row := range s.visible(s.Roots) {
			appendRow(row, "")
			root := id(row, "rpid")
			for _, child := range s.visible(s.Threads[root]) {
				if r := id(child, "root"); r != "" && r != root {
					return OfflineComments{}, invalid
				}
				appendRow(child, root)
			}
		}
	}
	if err := file.validate(); err != nil {
		return OfflineComments{}, err
	}
	return file, nil
}

func (f OfflineComments) validate() error {
	if f.Version != 1 || f.Application != "bilibili" || !validWork.MatchString(f.BVID) || f.SyncedAt <= 0 || f.Comments == nil || f.Closed && len(f.Comments) != 0 {
		return invalid
	}
	roots := map[string]string{}
	for _, c := range f.Comments {
		if _, ok := roots[c.ID]; ok || !positiveID.MatchString(c.ID) || c.Time < 0 || c.Likes < 0 {
			return invalid
		}
		roots[c.ID] = c.Root
	}
	for _, c := range f.Comments {
		if c.Root == "" {
			if c.Parent != "" {
				return invalid
			}
			continue
		}
		if r, ok := roots[c.Root]; !ok || r != "" {
			return invalid
		}
		// A deleted intermediate parent may be missing. Never attach a reply
		// to a parent from another thread.
		if c.Parent != "" && c.Parent != c.Root {
			if r, ok := roots[c.Parent]; !positiveID.MatchString(c.Parent) || c.Parent == c.ID || ok && r != c.Root {
				return invalid
			}
		}
	}
	return nil
}

func ReadPage(input io.Reader, q Query) (map[string]any, error) {
	var file OfflineComments
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if dec.Decode(&file) != nil || dec.Decode(new(any)) != io.EOF || file.validate() != nil {
		return nil, invalid
	}
	s := Snapshot{Checked: file.SyncedAt, Closed: file.Closed, Threads: map[string][]map[string]any{}}
	for _, c := range file.Comments {
		action := "0"
		if c.Liked {
			action = "1"
		}
		row := map[string]any{
			"rpid_str": c.ID, "root_str": c.Root, "parent_str": c.Parent,
			"ctime": strconv.FormatInt(c.Time, 10), "like": strconv.FormatInt(c.Likes, 10), "action": action,
			"member": map[string]string{"uname": c.Author}, "content": map[string]string{"message": c.Message},
		}
		if c.Root == "" {
			s.Roots = append(s.Roots, row)
		} else {
			s.Threads[c.Root] = append(s.Threads[c.Root], row)
		}
	}
	for _, r := range s.Roots {
		r["rcount"] = len(s.Threads[id(r, "rpid")])
	}
	out, err := s.Page(q, nil)
	if err != nil {
		return nil, err
	}
	out["application"], out["bvid"] = file.Application, file.BVID
	return out, nil
}

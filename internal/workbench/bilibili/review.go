package bilibili

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ReviewSet is an immutable local input for one work. Missing author IDs in
// older browser snapshots cannot establish that a target is eligible.
type ReviewSet struct {
	Targets                    map[string]ReviewTarget
	Checked, CatalogAt, NoteAt int64
	Note, NoteVersion, AID     string
	Title, Description         string
	Items                      []ReviewTarget
	Reactions                  []ReactionTarget
	Unknown                    int
}

type ReactionTarget struct {
	ReviewTarget
	Liked, Own bool
}

type ReviewTarget struct {
	Pictures     int    `json:"pictures,omitempty"`
	Missing      bool   `json:"missing,omitempty"`
	Keys         string `json:"-"`
	RootPictures int    `json:"-"`
	Observation  string `json:"observation,omitempty"`
	Created      int64  `json:"created,omitempty"`
	ID           string `json:"id"`
	Root         string `json:"root"`
	Author       string `json:"author"`
	Text         string `json:"text"`
	RootText     string `json:"-"`
	Identity     string `json:"identity"`
}

func (s Snapshot) Review(mid string) (ReviewSet, error) {
	set := ReviewSet{Checked: s.Checked, Targets: map[string]ReviewTarget{}}
	if !positiveID.MatchString(mid) || s.Checked == 0 {
		return set, errors.New("请先刷新评论")
	}
	if s.Closed {
		return set, nil
	}
	seen := map[string]bool{}
	for _, row := range s.visible(s.Roots) {
		root := id(row, "rpid")
		if !positiveID.MatchString(root) || seen[root] {
			return set, errors.New("评论编号异常，请刷新评论")
		}
		seen[root] = true
		children := s.visible(s.Threads[root])
		mine := map[string]bool{root: id(row, "mid") == mid}
		replied := map[string]bool{}
		complete := true
		for _, child := range children {
			rid := id(child, "rpid")
			if !positiveID.MatchString(rid) || seen[rid] || id(child, "root") != root {
				return set, errors.New("楼层编号异常，请刷新评论")
			}
			seen[rid] = true
			author := id(child, "mid")
			if !positiveID.MatchString(author) {
				complete = false
				break
			}
			if author == mid {
				mine[rid] = true
				p := id(child, "parent")
				if p == "0" || p == "" {
					p = root
				}
				replied[p] = true
			}
		}
		if !complete || !positiveID.MatchString(id(row, "mid")) {
			set.Unknown++
			continue
		}
		add := func(r map[string]any, rootText string, addressed bool) {
			rid := id(r, "rpid")
			text := strings.TrimSpace(nested(r, "content", "message"))
			// Bind a reviewed reply to the original author's identity, parent, text
			// and thread without exposing additional member IDs to the model.
			digest := sha256.Sum256([]byte(strings.Join([]string{root, id(row, "mid"), rootText, rid, id(r, "mid"), id(r, "parent"), text}, "\x00")))
			created, _ := strconv.ParseInt(field(r["ctime"]), 10, 64)
			t := ReviewTarget{Created: created, ID: rid, Root: root, Text: text, Author: nested(r, "member", "uname"), RootText: rootText, Identity: fmt.Sprintf("%x", digest)}
			sources := []map[string]any{r}
			if rid != root {
				sources = []map[string]any{row, r}
			}
			for _, part := range sources {
				c, _ := part["content"].(map[string]any)
				links := field(c["image_sources"])
				if links != "" || c["invalid_image"] == true {
					t.Identity = fmt.Sprintf("%x", sha256.Sum256([]byte(t.Identity+"\x00"+id(part, "rpid")+"\x00"+links)))
					if links != "" {
						t.Pictures += len(strings.Split(links, "\n"))
					}
					if c["invalid_image"] == true || c["missing_image"] == true {
						t.Missing = true
					}
					if keys := field(c["image_keys"]); keys != "" {
						t.Keys += keys + "\n"
					}
					if partID := id(part, "rpid"); partID != rid {
						t.RootPictures = t.Pictures
					}
				}
			}
			set.Targets[rid] = t
			if a := field(r["action"]); a == "1" || a == "0" {
				set.Reactions = append(set.Reactions, ReactionTarget{t, a == "1", mine[rid]})
			}
			if addressed && !mine[rid] && !replied[rid] && (text != "" || t.Pictures > t.RootPictures) {
				set.Items = append(set.Items, t)
			}
		}
		add(row, "", true)
		for _, child := range children {
			parent := id(child, "parent")
			if parent == "" || parent == "0" {
				parent = root
			}
			add(child, nested(row, "content", "message"), mine[parent])
		}
	}
	return set, nil
}

package biliplatform

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"testing"
)

func TestReadCommentsRejectsPartialSnapshots(t *testing.T) {
	root := map[string]any{"rpid": "7", "oid": "42", "type": "1", "mid": "20", "root": "0", "rcount": "1"}
	child := map[string]any{"rpid": "8", "oid": "42", "type": "1", "mid": "30", "root": "7"}
	for _, test := range []string{"ok", "short", "missing count", "different work", "closed thread", "changed author", "duplicate id"} {
		t.Run(test, func(t *testing.T) {
			get := func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
				page := map[string]any{"count": "1"}
				if path == "/x/v2/reply" {
					if test == "missing count" {
						delete(page, "count")
					}
					return map[string]any{"page": page, "replies": []any{root}}, nil
				}
				live, reply := root, child
				switch test {
				case "short":
					page["count"] = "2"
				case "different work":
					reply = map[string]any{"rpid": "8", "oid": "99", "type": "1", "mid": "30", "root": "7"}
				case "closed thread":
					return nil, ErrClosed
				case "changed author":
					live = map[string]any{"rpid": "7", "oid": "42", "type": "1", "mid": "21", "root": "0"}
				case "duplicate id":
					reply = map[string]any{"rpid": "7", "oid": "42", "type": "1", "mid": "30", "root": "7"}
				}
				return map[string]any{"page": page, "root": live, "replies": []any{reply}}, nil
			}
			threads, err := ReadComments(t.Context(), get, "42")
			if test == "ok" {
				if err != nil || len(threads) != 1 || len(threads[0].Children) != 1 {
					t.Fatalf("valid thread: %v %v", threads, err)
				}
			} else if err == nil || threads != nil || errors.Is(err, ErrClosed) {
				t.Fatalf("unsafe partial result: %v %v", threads, err)
			}
		})
	}
}

func TestRootPagesAndVerifiedFloorTotals(t *testing.T) {
	for _, tt := range []struct {
		name                        string
		roots, children, total, all int
		want                        bool
	}{
		{"video", 21, 33, 54, 54, true}, {"one page", 7, 1, 8, 8, true}, {"full last page", 20, 3, 23, 23, true},
		{"root count", 21, 33, 21, 54, true}, {"legacy", 21, 33, 21, -1, true}, {"empty", 0, 0, 0, 0, true},
		{"ambiguous legacy short", 7, 1, 8, -1, false}, {"short", 21, 32, 54, 54, false}, {"excess", 21, 34, 54, 54, false}, {"missing final root", 20, 33, 54, 54, false},
		{"changed", 21, 33, 54, 54, false}, {"repeat page", 21, 33, 54, 54, false}, {"bad aggregate", 21, 33, 54, 55, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			roots := make([]any, tt.roots)
			for i := range roots {
				count := 0
				if i == 0 {
					count = tt.children
				}
				roots[i] = map[string]any{"rpid": strconv.Itoa(i + 1), "oid": "42", "type": "1", "mid": "20", "root": "0", "rcount": strconv.Itoa(count)}
			}
			get := func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
				pn, _ := strconv.Atoi(q.Get("pn"))
				if pn > 4 {
					t.Fatal("unbounded paging")
				}
				start := (pn - 1) * PageSize
				page := map[string]any{"num": strconv.Itoa(pn)}
				data := map[string]any{"page": page}
				if path == "/x/v2/reply" {
					page["count"] = strconv.Itoa(tt.total)
					if tt.all >= 0 {
						page["acount"] = strconv.Itoa(tt.all)
					}
					if pn == 2 && tt.name == "changed" {
						page["count"] = "53"
					}
					if pn == 2 && tt.name == "repeat page" {
						page["num"] = "1"
					}
					data["replies"] = roots[start:min(start+PageSize, len(roots))]
				} else {
					page["count"] = strconv.Itoa(tt.children)
					data["root"] = roots[0]
					var children []any
					for i := start; i < min(start+PageSize, tt.children); i++ {
						children = append(children, map[string]any{"rpid": strconv.Itoa(100 + i), "oid": "42", "type": "1", "root": "1", "parent": "1", "mid": "30"})
					}
					data["replies"] = children
				}
				return data, nil
			}
			result, err := ReadComments(t.Context(), get, "42")
			if tt.want {
				if err != nil || len(result) != tt.roots || tt.roots > 0 && len(result[0].Children) != tt.children {
					t.Fatal(len(result), err)
				}
			} else if result != nil || !errors.Is(err, ErrIncompleteList) {
				t.Fatal(len(result), err)
			}
		})
	}
}

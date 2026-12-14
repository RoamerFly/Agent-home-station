package biliplatform

import (
	"context"
	"errors"
	"net/url"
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

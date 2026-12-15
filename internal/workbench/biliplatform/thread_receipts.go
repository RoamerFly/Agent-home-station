package biliplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Recent successful submissions can precede their appearance in the public
// thread. Keep receipt-backed copies separate from rows returned by the thread.
func RecentThreadReplies(ctx context.Context, dir, mid, work, root string, now time.Time) []map[string]any {
	if ctx.Err() != nil || !biliInteger.MatchString(mid) || !biliInteger.MatchString(root) || work == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type receipt struct {
		acceptedAt time.Time
		row        map[string]any
	}
	var found []receipt
	deleted := map[string]time.Time{}
	cutoff := now.Add(-24 * time.Hour)
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(cutoff) || info.Size() > 8<<20 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var op map[string]any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&op) != nil || decoder.Decode(new(any)) != io.EOF || op["state"] != "accepted" || op["account_mid"] != mid ||
			op["kind"] != "video" || op["bvid"] != work || op["root"] != root {
			continue
		}
		switch op["action"] {
		case "reply":
			reply := biliMap(biliMap(op["result"])["reply"])
			id := biliCommentID(reply, "rpid")

			if !biliInteger.MatchString(id) || id == root || !matches(reply, "rpid", id) || !matches(reply, "root", root) ||
				!matches(reply, "mid", mid) || !matches(biliMap(reply["member"]), "mid", mid) ||
				strings.TrimSpace(biliString(biliMap(reply["content"])["message"])) == "" {
				continue
			}
			found = append(found, receipt{acceptedAt: info.ModTime(), row: reply})
		case "delete":
			target := biliString(op["target"])
			// A legacy deletion with no usable target can invalidate any
			// older preview on this floor. Never resurrect deleted content.
			if !biliInteger.MatchString(target) {
				target = root
			}
			if info.ModTime().After(deleted[target]) {
				deleted[target] = info.ModTime()
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		return found[i].acceptedAt.Before(found[j].acceptedAt)
	})
	var replies []map[string]any
	seen := map[string]bool{}
	for _, record := range found {
		id := biliCommentID(record.row, "rpid")
		if seen[id] || !record.acceptedAt.After(deleted[id]) || !record.acceptedAt.After(deleted[root]) {
			continue
		}
		seen[id] = true
		replies = append(replies, biliMap(Wire(record.row)))
	}
	return replies
}

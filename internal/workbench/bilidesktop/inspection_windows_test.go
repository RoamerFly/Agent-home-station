package bilidesktop

import (
	"strings"
	"testing"
	"wechat-bot/internal/workbench/bilibili"
)

func TestInspectOriginalThread(t *testing.T) {
	row := func(id, mid, parent, text string) map[string]any {
		return map[string]any{"rpid": id, "mid": mid, "parent": parent, "root": "1", "action": "0", "content": map[string]any{"message": text}}
	}
	root := row("1", "101", "0", "root")
	root["root"] = "0"
	child := row("2", "102", "1", "child")
	kids := []map[string]any{child, row("3", "101", "1", "same"), row("4", "100", "2", "same"), row("5", "101", "2", "different")}
	snap := interactionSnapshot("1", root, kids)
	set, err := snap.Review("101")
	if err != nil {
		t.Fatal(err)
	}
	in := bilibili.Submission{MID: "101", Root: "1", ID: "2", Identity: set.Targets["2"].Identity, Text: "same"}
	check := func(want string) {
		t.Helper()
		msg, e := inspectThread(in, root, kids)
		if e != nil || !strings.Contains(msg, want) {
			t.Fatalf("want %s got %q %v", want, msg, e)
		}
	}
	check("未见")
	kids = append(kids, row("6", "101", "2", "same"), row("7", "101", "2", "same"))
	check("候选编号 6、7")
	in.Operation = bilibili.Like
	check("未点赞")
	child["action"] = "1"
	in.Operation = bilibili.Unlike
	check("已点赞")
	delete(child, "action")
	if _, e := inspectThread(in, root, kids); e == nil {
		t.Fatal("missing action")
	}
	child["mid"] = "107"
	check("原评论已变化")
}

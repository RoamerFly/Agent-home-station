package resourcepolicy

import (
	"path/filepath"
	"testing"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestResourceIntersection(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	a := portablebridge.Approval{Directory: filepath.Join(root, "tool"), Descriptor: "fixture", Python: "fixture"}
	g := Grant{Directory: dir, Rights: projectbridge.Rights{ID: "session", Ops: []string{"read"}}, Document: a, DocumentOutput: a, Audio: a}
	if !g.Allows(documentbridge.Name) || g.Allows(documentbridge.OutputName) || g.Allows(audiobridge.Name) || g.Allows("unknown") {
		t.Fatal("read only")
	}
	g.Rights.Ops = append(g.Rights.Ops, "create")
	if !g.Allows(documentbridge.OutputName) || !g.Allows(audiobridge.Name) {
		t.Fatal("missing output")
	}
	for _, p := range []string{root, a.Directory, filepath.Join(a.Directory, "work"), "relative", "", dir + ":stream"} {
		g.Directory = p
		if g.Allows(documentbridge.Name) || g.Allows(audiobridge.Name) {
			t.Fatal("unsafe tree", p)
		}
	}
	g.Directory = dir
	g.Rights.ID = ""
	if g.Allows(documentbridge.Name) {
		t.Fatal("withdrawn session")
	}
}

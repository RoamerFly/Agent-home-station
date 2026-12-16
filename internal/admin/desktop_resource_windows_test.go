package admin

import (
	"path/filepath"
	"testing"
	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/externalbridge"
)

func TestDesktopResourceSeparation(t *testing.T) {
	root := t.TempDir()
	m := &Manager{dir: root, bridge: projectTestBridge{windowsBridge{root}}}
	p := m.bridge.projects(m).(*desktopProjects)
	dir := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	if !p.separateResources(dir) {
		t.Fatal("empty grants")
	}
	if err := p.writeComfy(p.comfyFile(), map[string]desktopComfyGrant{"first": {Approved: comfybridge.Grant{Directory: filepath.Join(dir, "workflows")}}}); err != nil {
		t.Fatal(err)
	}
	if p.separateResources(dir) || !p.separateResources(other) {
		t.Fatal("workflow overlap")
	}
	if err := p.writeComfy(p.externalFile(), map[string]desktopExternalGrant{"second": {Approved: externalbridge.Grant{File: filepath.Join(other, "services.json")}}}); err != nil {
		t.Fatal(err)
	}
	if p.separateResources(other) {
		t.Fatal("external overlap")
	}
}

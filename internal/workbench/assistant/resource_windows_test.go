package assistant

import (
	"path/filepath"
	"testing"
	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/externalbridge"
)

func TestResourceSeparation(t *testing.T) {
	for _, app := range []string{"bilibili", "douyin"} {
		s := New(t.TempDir(), app)
		root := t.TempDir()
		dir := filepath.Join(root, "project")
		other := filepath.Join(root, "other")
		workflow := filepath.Join(dir, "workflows")
		if !s.separateFromProject(workflow) {
			t.Fatal("no grant")
		}
		var current projectGrant
		if err := s.record(projectRecord, &current, func() error { current = projectGrant{ID: "synthetic", Directory: dir}; return nil }); err != nil {
			t.Fatal(err)
		}
		if s.separateFromProject(workflow) || s.separateFromProject(root) || !s.separateFromProject(other) {
			t.Fatal("project first")
		}
		s.comfy.Store(&comfyGrant{approved: comfybridge.Grant{Directory: workflow}})
		if s.separateResources(dir) || !s.separateResources(other) {
			t.Fatal("workflow first")
		}
		s.comfy.Store(nil)
		s.public.Store(&publicGrant{external: &externalbridge.Grant{File: filepath.Join(dir, "services.json")}})
		if s.separateResources(dir) || !s.separateResources(other) {
			t.Fatal("external first")
		}
	}
}

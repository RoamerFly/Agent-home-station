package station

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/comfyui"
)

func TestLocalComfyNodeOwnerApprovalAndRevocation(t *testing.T) {
	f, r := comfyDeploymentFixture(t)
	r.CustomNodes = comfyNodesPath(f.dir)
	if err := os.MkdirAll(filepath.Join(r.CustomNodes, "扩展", "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	source := r.CustomNodes
	write := func(value string) {
		if err := os.WriteFile(filepath.Join(source, "扩展", "config.json"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("v1")
	read := func() (string, bool) {
		code, v := f.request("GET", comfyDeploymentRoute, nil, false)
		review, ok := v["custom_nodes_review"].(map[string]any)
		if code != 200 || !ok || review["path"] != r.CustomNodes || review["files"] != float64(1) || review["bytes"] != float64(2) {
			t.Fatalf("missing review %d %#v", code, v)
		}
		return review["sha256"].(string), v["configured"] == true
	}
	first, _ := read()
	r.CustomNodesSHA256 = first
	input := comfyDeploymentInput("unconfigured", r)
	if code, _ := f.request("PUT", comfyDeploymentRoute, input, true); code != 400 {
		t.Fatal("blanket approval admitted nodes", code)
	}
	input["approve_custom_nodes"] = true
	write("v2")
	if code, _ := f.request("PUT", comfyDeploymentRoute, input, true); code != 409 {
		t.Fatal("stale review accepted", code)
	}
	write("v1")
	code, saved := f.request("PUT", comfyDeploymentRoute, input, true)
	if code != 200 {
		t.Fatalf("save %d %#v", code, saved)
	}
	service := newLocalComfyServiceAt(f.dir, f.root)
	const fish = "dafeiyu"
	ctx := t.Context()
	info, err := service.Info(ctx, fish)
	if err != nil {
		t.Fatal(err)
	}
	private, err := service.ensurePrivateScope(fish)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := stageComfyNodes(ctx, private, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(snapshot, "扩展", "assets")); err != nil {
		t.Fatal(err)
	}
	if err = service.checkLease(ctx, fish, info.Binding); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(localComfyArguments(localComfyRegistration{CustomNodes: snapshot}, "main", "front", private), " ")
	if strings.Contains(args, filepath.Dir(r.CustomNodes)) || !strings.Contains(args, "--base-directory "+filepath.Dir(snapshot)) {
		t.Fatalf("mutable source in arguments %s", args)
	}
	path := stationToolRegistrationPath(f.dir, localComfyRegistrationFile)
	before, _ := os.ReadFile(path)
	result, err := fetchComfyResult(ctx, func(ctx context.Context) error { return service.checkLease(ctx, fish, info.Binding) }, func() (string, error) {
		write("v2")
		return "fixture", nil
	})
	if err == nil || result != "" {
		t.Fatal("result returned after source changed during fetch")
	}
	second, configured := read()
	if first == second || configured {
		t.Fatal("changed dependency still approved")
	}
	if _, err = service.Info(ctx, fish); !errors.Is(err, errComfyNodes) {
		t.Fatal("backend admitted changed nodes", err)
	}
	old := &localComfyLeasedClient{verify: func(ctx context.Context) error { return service.checkLease(ctx, fish, info.Binding) }}
	denied := func() {
		t.Helper()
		if err := old.Submit(ctx, comfyui.Prepared{}); err == nil {
			t.Fatal("submitted after change")
		}
		if _, err := old.FetchPNG(ctx, comfyui.JobRef{}, 0); err == nil {
			t.Fatal("fetched after change")
		}
		if _, err := old.FetchMP4(ctx, comfyui.JobRef{}); err == nil {
			t.Fatal("fetched video after change")
		}
	}
	denied()
	if b, err := os.ReadFile(filepath.Join(snapshot, "扩展", "config.json")); err != nil || string(b) != "v1" {
		t.Fatal("mutable snapshot", err)
	}
	input["revision"] = saved["revision"]
	if code, _ = f.request("PUT", comfyDeploymentRoute, input, true); code != 409 {
		t.Fatal("old digest retained", code)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("stale approval changed registration")
	}
	r.CustomNodesSHA256 = second
	input["configuration"] = r
	code, saved = f.request("PUT", comfyDeploymentRoute, input, true)
	if code != 200 {
		t.Fatalf("renew %d %#v", code, saved)
	}
	now, err := service.Info(ctx, fish)
	if err != nil || now.Binding == info.Binding {
		t.Fatal("node version not bound", err)
	}
	denied()
	r.CustomNodes, r.CustomNodesSHA256 = "", ""
	if code, _ = f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput(saved["revision"].(string), r), true); code != 200 {
		t.Fatal("revoke", code)
	}
	if err = service.checkLease(ctx, fish, now.Binding); err == nil {
		t.Fatal("revoked lease admitted")
	}
	write("v3")
	if _, err = service.Info(ctx, fish); err != nil {
		t.Fatal("disabled nodes affected startup", err)
	}
}

func TestLocalComfyNodeSnapshotRejectsChangesAndCancellation(t *testing.T) {
	ctx := t.Context()
	src, private := t.TempDir(), t.TempDir()
	review, err := reviewComfyNodes(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := localComfyRegistration{CustomNodes: src, CustomNodesSHA256: review.SHA256}
	if err = os.Mkdir(filepath.Join(src, "added"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = stageComfyNodes(ctx, private, r); !errors.Is(err, errComfyNodes) {
		t.Fatal("new directory overlooked", err)
	}
	if files, err := os.ReadDir(filepath.Join(private, "node-versions")); err != nil || len(files) != 0 {
		t.Fatal("unapproved stage left behind", err)
	}
	review, err = reviewComfyNodes(ctx, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.CustomNodesSHA256 = review.SHA256
	snap, err := stageComfyNodes(ctx, private, r)
	if err != nil {
		t.Fatal(err)
	}
	if reused, err := stageComfyNodes(ctx, private, r); err != nil || snap != reused {
		t.Fatal("reuse", err)
	}
	if err = os.WriteFile(filepath.Join(snap, "extra.py"), []byte("# fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = stageComfyNodes(ctx, private, r); !errors.Is(err, errComfyNodes) {
		t.Fatal("tampered snapshot admitted", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = reviewComfyNodes(cancelled, src, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}

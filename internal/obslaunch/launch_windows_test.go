package obslaunch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewViewer(t *testing.T) {
	ctx := context.Background()
	calls := 0
	var path string
	open := func(_ context.Context, p string) error { calls++; path = p; return nil }
	live := func() bool { return true }
	if _, err := handle(ctx, t.TempDir(), Request{Action: "open"}, live, open); err == nil || calls != 0 {
		t.Fatal("missing viewer")
	}
	root := os.Getenv("AHS_OBS_TOOLS")
	if root == "" {
		t.Skip("set AHS_OBS_TOOLS to exercise a built viewer")
	}
	result, err := handle(ctx, root, Request{Action: "inspect"}, live, open)
	if err != nil {
		t.Fatal(err)
	}
	s := result.(Source)
	q := Request{Action: "open", Selected: s}
	q.Selected.Binary = "changed"
	if _, err = handle(ctx, root, q, live, open); err == nil {
		t.Fatal("changed viewer accepted")
	}
	q.Selected = s
	if _, err = handle(ctx, root, q, func() bool { return false }, open); err == nil || calls != 0 {
		t.Fatal("stale owner")
	}
	if _, err = handle(ctx, root, q, live, open); err != nil || calls != 1 || path != filepath.Join(s.Directory, "Tool.exe") {
		t.Fatalf("open %q %v", path, err)
	}
}

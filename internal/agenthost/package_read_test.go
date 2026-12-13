package agenthost

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReadPackageLimitsPagesToManifest(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "adapter"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"app.json": "{}", "adapter/one.txt": "needle one\nneedle two\n", "a-private.txt": "needle private\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := Host{Config: Config{Mode: "read", Roots: []string{root}, TimeoutSeconds: 60, OutputBytes: 16000}}
	call := func(tool, scope string, args map[string]any, allow bool) map[string]any {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		v, err := h.ReadPackage(t.Context(), tool, raw, "app.json", scope, map[string]string{"adapter/one.txt": "verified"})
		if !allow {
			if err == nil || v != nil {
				t.Fatalf("%s unexpectedly allowed: %v", tool, v)
			}
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return v.(map[string]any)
	}
	page := call("server_list", "first", map[string]any{"path": root, "limit": 1}, true)
	if page["total"] != 2 || page["next_offset"] != 1 {
		t.Fatal(page)
	}
	call("server_read", "first", map[string]any{"path": filepath.Join(root, "a-private.txt")}, false)
	call("server_write", "first", map[string]any{"path": filepath.Join(root, "app.json"), "content": "changed"}, false)
	args := map[string]any{"path": root, "content": "needle", "limit": 1, "exclude_dirs": []string{}}
	first := call("server_search", "first", args, true)
	cursor := first["next_cursor"].(string)
	args["cursor"] = cursor
	second := call("server_search", "first", args, true)
	for i, p := range []map[string]any{first, second} {
		hits := p["matches"].([]map[string]any)
		if len(hits) != 1 || hits[0]["line"] != i+1 || hits[0]["path"] != filepath.Join(root, "adapter", "one.txt") {
			t.Fatal(p)
		}
	}
	call("server_search", "changed", args, false)
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var pos searchCursor
	if err != nil || json.Unmarshal(raw, &pos) != nil {
		t.Fatal(cursor)
	}
	// A still-valid binding cannot authorize a non-member as a resume point.
	forged, err := json.Marshal(searchCursor{Binding: pos.Binding, Path: "a-private.txt"})
	if err != nil {
		t.Fatal(err)
	}
	args["cursor"] = base64.RawURLEncoding.EncodeToString(forged)
	call("server_search", "first", args, false)
}

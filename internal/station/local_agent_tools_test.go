package station

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalAgentToolsListsOnlyRegisteredProjects(t *testing.T) {
	base := t.TempDir()
	f := newLocalHomeFixture(t, filepath.Join(base, "data"), filepath.Join(base, "workspaces"))
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(f.root, "home", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("public_workspace/manifests/synthetic.json", `{"id":"synthetic","name":"示例工具","entry":"projects/synthetic","source_url":"https://example.com"}`)
	write("public_workspace/projects/synthetic/main.py", "print('synthetic')")
	write("public_workspace/projects/synthetic/helper.py", "print('helper')")
	write("public_workspace/projects/synthetic/README.md", "# 使用说明")
	write("public_workspace/projects/unlisted/main.py", "print('unlisted')")
	write("pri_workspace/account/conversations/thread/projects/private/main.py", "print('private')")
	write("public_workspace/manifests/escaped.json", `{"id":"escaped","name":"escaped","entry":"../pri_workspace/account"}`)

	if code, _ := f.request(http.MethodGet, localAgentToolsRoute, nil, false); code != http.StatusUnauthorized {
		t.Fatalf("anonymous request = %d", code)
	}
	f.login()
	code, out := f.request(http.MethodGet, localAgentToolsRoute, nil, false)
	if code != http.StatusOK || out["skipped"] != float64(1) || out["runner_available"] != false {
		t.Fatalf("catalog = %d %#v", code, out)
	}
	items := out["tools"].([]any)
	if len(items) != 1 {
		t.Fatalf("unexpected projects: %#v", items)
	}
	row := items[0].(map[string]any)
	if row["script"] != "main.py" || row["id"] != "synthetic" || row["source_url"] != nil || row["readme"] != nil {
		t.Fatalf("unexpected catalog row: %#v", row)
	}
	code, out = f.request(http.MethodGet, localAgentToolsRoute+"/synthetic", nil, false)
	if code != http.StatusOK || out["tool"].(map[string]any)["readme"] != "# 使用说明" || out["latest"] != nil {
		t.Fatalf("detail = %d %#v", code, out)
	}
	code, out = f.request(http.MethodGet, localAgentToolsRoute+"/synthetic/source?script=main.py", nil, false)
	if code != http.StatusOK || out["source"] != "print('synthetic')" {
		t.Fatalf("source = %d %#v", code, out)
	}
	if code, _ = f.request(http.MethodGet, localAgentToolsRoute+"/synthetic/source?script=../unlisted/main.py", nil, false); code != http.StatusNotFound {
		t.Fatalf("unlisted source = %d", code)
	}
	route := localAgentToolsRoute + "/synthetic/runs"
	in := localAgentToolInput{Script: "main.py", Key: "synthetic-request-001"}
	if code, _ = f.request(http.MethodPost, route, in, false); code != http.StatusForbidden {
		t.Fatalf("start without CSRF = %d", code)
	}
	in.Script = "../unlisted/main.py"
	if code, _ = f.request(http.MethodPost, route, in, true); code != http.StatusBadRequest {
		t.Fatalf("unregistered entry = %d", code)
	}
	in.Script = "main.py"
	if code, _ = f.request(http.MethodPost, route, in, true); code != http.StatusServiceUnavailable {
		t.Fatalf("start without isolated runner = %d", code)
	}
}

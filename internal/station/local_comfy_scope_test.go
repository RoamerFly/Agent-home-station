package station

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/comfyui"
)

func TestDirectComfyWechatScope(t *testing.T) {
	f, r := comfyDeploymentFixture(t)
	if code, _ := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", r), true); code != 200 {
		t.Fatal(code)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 48, 24))); err != nil {
		t.Fatal(err)
	}
	b := &syntheticLocalComfy{root: r.Workflows, fish: record.FishID, image: comfyui.Image{Data: buf.Bytes(), SHA256: localComfyDigest(buf.Bytes()), Width: 48, Height: 24}}
	setUpLocalComfyChat(t, f, b)
	a, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	post := func(scope, request, action string, extra map[string]any, want int) map[string]any {
		t.Helper()
		data := map[string]any{"request_id": request, "wechat_scope": scope, "action": action}
		for k, v := range extra {
			data[k] = v
		}
		code, res := f.request("POST", "/api/local/project-tools/comfyui/action", data, true)
		if code != want {
			t.Fatalf("%s expected %d got %d %.270v", request, want, code, res)
		}
		view, _ := res["result"].(map[string]any)
		return view
	}
	run := map[string]any{"workflow_id": "smoke", "inputs": map[string]any{"width": 48}, "shared_only": true}
	id := post(a, "wechat-1", "run", run, 200)["job_id"].(string)
	post(a, "wechat-1", "run", run, 200)
	post(other, "wechat-1", "run", run, 409)
	if b.submits != 1 {
		t.Fatal("duplicate submission")
	}
	for _, scope := range []string{other, ""} {
		for _, action := range []string{"cancel", "status"} {
			post(scope, "wx-other-"+action, "job", map[string]any{"job_id": id, "job_action": action}, 409)
		}
		v := post(scope, "wx-most-recent", "job", nil, 200)
		if jobs, ok := v["jobs"].([]any); !ok || len(jobs) != 0 || v["job_id"] != nil {
			t.Fatal("recent jobs leaked")
		}
	}
	post(other, "wx-wrong-proof", "job", map[string]any{"job_id": id, "legacy_job_id": id}, 409)
	if b.cancels != 0 {
		t.Fatal("foreign cancellation")
	}
	b.state = comfyui.Completed
	result := post(a, "wx-latest-own", "job", nil, 200)
	if result["state"] != "completed" || result["job_id"] != id || b.fetches != 2 {
		t.Fatalf("auto-finalize %.240v", result)
	}
	snapshot := post(a, "wx-own-status", "job", map[string]any{"job_id": id}, 200)
	ids, ok := snapshot["artifact_ids"].([]any)
	if !ok || len(ids) != 2 {
		t.Fatal("missing artifacts", snapshot)
	}
	for _, artifact := range ids {
		args := map[string]any{"artifact_id": artifact}
		if got := post(a, "wx-attach", "artifact", args, 200); got["job_id"] != id || got["wechat_scope"] != a {
			t.Fatal(got)
		}
		post(other, "wx-attach", "artifact", args, 409)
		post("", "wx-attach", "artifact", args, 400)
	}
	post(a, "wx-cancel-own", "job", map[string]any{"job_id": id, "job_action": "cancel"}, 200)
	post(a, "wx-attach", "artifact", map[string]any{"artifact_id": ids[0]}, 409)
	// Old direct jobs are never included by default. A recorded run can
	// recover just the one original WeChat job, never a local desktop job.
	legacy := post("", "wechat-comfy-"+strings.Repeat("d", 64), "run", run, 200)["job_id"].(string)
	post(a, "wx-no-proof", "job", map[string]any{"job_id": legacy}, 409)
	post(a, "wx-old-proof", "job", map[string]any{"job_id": legacy, "legacy_job_id": legacy}, 200)
	post(a, "wx-legacy-cancel", "job", map[string]any{"job_id": legacy, "legacy_job_id": legacy, "job_action": "cancel"}, 200)
	desktop := post("", "desktop-only", "run", run, 200)["job_id"].(string)
	post(a, "wx-claim-desktop", "job", map[string]any{"job_id": desktop, "legacy_job_id": desktop}, 409)
}

func TestDirectComfyStagedReferences(t *testing.T) {
	f, r := comfyDeploymentFixture(t)
	if code, _ := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", r), true); code != 200 {
		t.Fatal(code)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	setUpLocalComfyChat(t, f, &syntheticLocalComfy{root: r.Workflows, fish: record.FishID})
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	stage := func(scope string, data []byte, want int) string {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"data_base64": base64.StdEncoding.EncodeToString(data), "sha256": localComfyDigest(data), "wechat_scope": scope})
		req := httptest.NewRequest("POST", "/", bytes.NewReader(payload))
		w := httptest.NewRecorder()
		f.handler.chat.comfyInputUpload(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		if want != 200 {
			return ""
		}
		var res map[string]string
		if json.Unmarshal(w.Body.Bytes(), &res) != nil || res["wechat_scope"] != scope || res["filename"] == "" {
			t.Fatal("bad receipt")
		}
		return res["filename"]
	}
	dataDir := f.handler.home.dataDir
	for _, item := range []struct {
		p    localComfyWorkflowParameter
		data []byte
	}{
		{localComfyWorkflowParameter{ID: "input_image_2", Kind: "image", Input: "image"}, buf.Bytes()},
		{localComfyWorkflowParameter{ID: "input_video", Kind: "string", Input: "file"}, []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isom")},
	} {
		name := stage(a, item.data, 200)
		if name == stage(b, item.data, 200) || name != stage(a, item.data, 200) {
			t.Fatal("scope not stable")
		}
		wf := localComfyWorkflow{Parameters: []localComfyWorkflowParameter{item.p}}
		check := func(scope, value string) bool {
			raw, _ := json.Marshal(value)
			return checkComfyInputs(wf, dataDir, record.FishID, scope, map[string]json.RawMessage{item.p.ID: raw}) == nil
		}
		if !check(a, name) || check(b, name) || check("", name) || check(a, "arbitrary.png") || check(a, "../"+name) {
			t.Fatal("reference authorization")
		}
		path := filepath.Join(stationToolPrivateDir(dataDir, "comfyui"), localComfyFishHash(record.FishID), "input", name)
		if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if check(a, name) {
			t.Fatal("tampered reference accepted")
		}
	}
	grant := f.handler.chat.grants.View()
	grant.Media = false
	if _, err := f.handler.chat.grants.Save(grant); err != nil {
		t.Fatal(err)
	}
	stage(a, buf.Bytes(), 403)
}

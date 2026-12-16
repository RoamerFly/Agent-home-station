package station

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"strconv"
	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
)

func TestDirectComfyStatusPublishesCompletedOutput(t *testing.T) {
	f, registration := comfyDeploymentFixture(t)
	if code, result := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", registration), true); code != http.StatusOK {
		t.Fatalf("configure deployment: %d %#v", code, result)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, 48, 24))); err != nil {
		t.Fatal(err)
	}
	backend := &syntheticLocalComfy{root: registration.Workflows, fish: record.FishID,
		image: comfyui.Image{Data: pngBytes.Bytes(), SHA256: localComfyDigest(pngBytes.Bytes()), Width: 48, Height: 24}}
	setUpLocalComfyChat(t, f, backend)
	const route = "/api/local/project-tools/comfyui/action"
	code, started := f.request("POST", route, map[string]any{"request_id": "comfy-complete-run", "action": "run", "workflow_id": "smoke", "inputs": map[string]any{"width": 48}}, true)
	if code != http.StatusOK {
		t.Fatalf("start: %d %#v", code, started)
	}
	jobID, _ := started["result"].(map[string]any)["job_id"].(string)
	backend.state = comfyui.Completed
	statusRequest := map[string]any{"request_id": "comfy-complete-status", "action": "job", "job_id": jobID}
	code, settled := f.request("POST", route, statusRequest, true)
	if code != http.StatusOK || settled["result"].(map[string]any)["state"] != "completed" || backend.fetches != 2 {
		t.Fatalf("completed output not published: %d %#v fetches=%d", code, settled, backend.fetches)
	}
	code, again := f.request("POST", route, statusRequest, true)
	if code != http.StatusOK || again["result"].(map[string]any)["state"] != "completed" || backend.fetches != 2 {
		t.Fatalf("status published twice: %d %#v fetches=%d", code, again, backend.fetches)
	}
	statusRequest["request_id"] = "comfy-reload-after-complete"
	code, restored := f.request("POST", route, statusRequest, true)
	if code != http.StatusOK || restored["result"].(map[string]any)["artifact_ids"] == nil || backend.fetches != 2 {
		t.Fatalf("completed artifact not restored from snapshot: %d %#v fetches=%d", code, restored, backend.fetches)
	}
	grants := f.handler.chat.grants.View()
	grants.Media = false
	if _, err := f.handler.chat.grants.Save(grants); err != nil {
		t.Fatal(err)
	}
	code, denied := f.request("POST", route, statusRequest, true)
	view := denied["result"].(map[string]any)
	if code != 200 || view["state"] != "artifact_unavailable" || view["persisted_state"] != "completed" || view["artifact_ids"] != nil || view["verification"] != nil || backend.fetches != 2 {
		t.Fatal("revoked output exposed", code, view)
	}
}

func TestDirectComfyCreatorRequestStaysInApplication(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili")
	registration := comfyFixtureRegistration(t, f)
	if code, result := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", registration), true); code != http.StatusOK {
		t.Fatalf("configure deployment: %d %#v", code, result)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, 48, 24))); err != nil {
		t.Fatal(err)
	}
	backend := &syntheticLocalComfy{root: registration.Workflows, fish: record.FishID,
		image: comfyui.Image{Data: pngBytes.Bytes(), SHA256: localComfyDigest(pngBytes.Bytes()), Width: 48, Height: 24}}
	setUpLocalComfyChat(t, f, backend)
	const route = "/api/local/project-tools/comfyui/action"
	id := "bili-comfy-creation-test"
	request := map[string]any{"request_id": id, "app_id": "bilibili", "action": "run", "workflow_id": "smoke", "inputs": map[string]any{"width": 48}}
	code, started := f.request("POST", route, request, true)
	if code != http.StatusOK || backend.submits != 1 {
		t.Fatalf("start: %d %#v submits=%d", code, started, backend.submits)
	}
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := store.LocalConversationRequest(t.Context(), in, id); err != nil || saved != nil {
		t.Fatalf("creation leaked into main chat: %#v %v", saved, err)
	}
	in.Thread = companion.LocalCreatorThread(in.Sender, "bilibili")
	if saved, err := store.LocalConversationRequest(t.Context(), in, id); err != nil || saved == nil || !saved.Completed {
		t.Fatalf("creator request missing: %#v %v", saved, err)
	}
	if code, reused := f.request("POST", route, request, true); code != http.StatusOK || reused["reused"] != true || backend.submits != 1 {
		t.Fatalf("creator replay: %d %#v submits=%d", code, reused, backend.submits)
	}
	jobID := started["result"].(map[string]any)["job_id"]
	for _, action := range []string{"status", "cancel"} {
		if code, _ := f.request("POST", route, map[string]any{"request_id": "main-foreign-" + action, "action": "job", "job_action": action, "job_id": jobID}, true); code != http.StatusConflict || backend.cancels != 0 {
			t.Fatalf("foreign job %s: status=%d cancels=%d", action, code, backend.cancels)
		}
	}
	backend.state = comfyui.Completed
	code, final := f.request("POST", route, map[string]any{"request_id": "bili-comfy-creation-status", "app_id": "bilibili", "action": "job", "job_id": jobID}, true)
	if code != http.StatusOK || final["result"].(map[string]any)["state"] != "completed" || backend.fetches != 2 {
		t.Fatalf("application output could not be registered: %d %#v fetches=%d", code, final, backend.fetches)
	}
}

func TestDirectComfyRunAndJobDoNotCallModel(t *testing.T) {
	f, registration := comfyDeploymentFixture(t)
	if code, result := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", registration), true); code != http.StatusOK {
		t.Fatalf("configure deployment: %d %#v", code, result)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	root := registration.Workflows
	backend := &syntheticLocalComfy{root: root, fish: record.FishID}
	setUpLocalComfyChat(t, f, backend)
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return nil, errors.New("model must not be called by direct ComfyUI tool")
	}
	const route = "/api/local/project-tools/comfyui/action"
	if code, _ := f.request("POST", route, map[string]any{"request_id": "missing-csrf", "action": "workflows"}, false); code != http.StatusForbidden {
		t.Fatalf("direct tool route lacked owner CSRF protection: %d", code)
	}
	request := map[string]any{"request_id": "wechat-comfy-run-1", "action": "run", "workflow_id": "smoke", "inputs": map[string]any{"width": 48}}
	code, result := f.request("POST", route, request, true)
	if code != http.StatusOK || backend.submits != 1 {
		t.Fatalf("direct run: %d %#v, submits=%d", code, result, backend.submits)
	}
	view, ok := result["result"].(map[string]any)
	if !ok || view["state"] == nil || view["job_id"] == nil {
		t.Fatalf("direct run did not return project job: %#v", result)
	}
	jobID, _ := view["job_id"].(string)
	// Read-only status is available while a foreground render or chat turn holds
	// the conversation lock, and the latest job can be discovered by itself.
	f.handler.chat.turn.Lock()
	code, latest := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-latest", "action": "jobs"}, true)
	if code != http.StatusOK {
		f.handler.chat.turn.Unlock()
		t.Fatalf("latest job blocked by chat turn: %d %#v", code, latest)
	}
	latestView, _ := latest["result"].(map[string]any)
	if latestView["job_id"] != jobID {
		f.handler.chat.turn.Unlock()
		t.Fatalf("latest job not selected: %#v", latestView)
	}
	code, statusWhileBusy := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-status-busy", "action": "job", "job_id": jobID}, true)
	f.handler.chat.turn.Unlock()
	if code != http.StatusOK || statusWhileBusy["result"] == nil {
		t.Fatalf("status blocked by chat turn: %d %#v", code, statusWhileBusy)
	}
	code, repeated := f.request("POST", route, request, true)
	if code != http.StatusOK || repeated["reused"] != true || backend.submits != 1 {
		t.Fatalf("same request repeated a model or job: %d %#v submits=%d", code, repeated, backend.submits)
	}
	request["inputs"] = map[string]any{"width": 49}
	if code, _ := f.request("POST", route, request, true); code != http.StatusConflict || backend.submits != 1 {
		t.Fatalf("changed request reused original source: %d submits=%d", code, backend.submits)
	}
	code, status := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-status-1", "action": "job", "job_id": jobID}, true)
	if code != http.StatusOK || status["result"] == nil {
		t.Fatalf("direct job status: %d %#v", code, status)
	}
	code, cancelled := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-cancel-1", "action": "job", "job_id": jobID, "job_action": "cancel"}, true)
	if code != http.StatusOK || backend.cancels != 1 {
		t.Fatalf("direct job cancel: %d %#v cancels=%d", code, cancelled, backend.cancels)
	}
	code, repeatedCancel := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-cancel-1", "action": "job", "job_id": jobID, "job_action": "cancel"}, true)
	if code != http.StatusOK || repeatedCancel["reused"] != true || backend.cancels != 1 {
		t.Fatalf("direct cancel was not idempotent: %d %#v cancels=%d", code, repeatedCancel, backend.cancels)
	}
	code, catalog := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-workflows-1", "action": "workflows"}, true)
	if code != http.StatusOK || !strings.Contains(fmt.Sprint(catalog["result"]), "Offline smoke") {
		t.Fatalf("direct workflows: %d %#v", code, catalog)
	}
	fileArgs := map[string]any{"action": "write", "root": "home", "path": "Temp/comfy-self-repair.json", "content": `{"model":"actual-file.safetensors"}`}
	code, written := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-file-write-1", "action": "files", "arguments": fileArgs}, true)
	if code != http.StatusOK || !strings.Contains(fmt.Sprint(written["result"]), "sha256") {
		t.Fatalf("direct file write: %d %#v", code, written)
	}
	code, read := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-file-read-1", "action": "files", "arguments": map[string]any{"action": "read", "root": "home", "path": "Temp/comfy-self-repair.json"}}, true)
	if code != http.StatusOK || !strings.Contains(fmt.Sprint(read["result"]), "actual-file.safetensors") {
		t.Fatalf("direct file read: %d %#v", code, read)
	}
	var starter localComfyWorkflowRegistry
	rawStarter, _ := localComfyStarters.ReadFile("comfy_starters/registry.json")
	if err := json.Unmarshal(rawStarter, &starter); err != nil {
		t.Fatal(err)
	}
	code, registered := f.request("POST", route, map[string]any{"request_id": "wechat-comfy-register-1", "action": "register", "arguments": starter.Workflows[0]}, true)
	if code != http.StatusOK || !strings.Contains(fmt.Sprint(registered["result"]), "registered") {
		t.Fatalf("direct workflow registration: %d %#v", code, registered)
	}
	if backend.submits != 1 {
		t.Fatal("read-only calls re-submitted job")
	}
	store, legacy, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	legacy.Text = "调用本机 project_comfy_run，workflow_id=smoke，inputs={}."
	legacy.OriginalText = &legacy.Text
	legacy.TraceID = "wechat-comfy-legacy-1"
	if err := store.Observe(legacy, localConversationConfig(""), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	code, old := f.request("POST", route, map[string]any{"request_id": legacy.TraceID, "action": "run", "workflow_id": "smoke"}, true)
	if code != http.StatusOK || old["reused"] != true || backend.submits != 1 {
		t.Fatalf("legacy request was resubmitted: %d %#v submits=%d", code, old, backend.submits)
	}
	oldView, _ := old["result"].(map[string]any)
	if oldView["state"] != "legacy_in_progress" {
		t.Fatalf("legacy state=%#v", oldView)
	}
	if err := store.AcceptLocalConversation(t.Context(), legacy, []string{"private synthetic result"}, localConversationConfig(""), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	code, old = f.request("POST", route, map[string]any{"request_id": legacy.TraceID, "action": "run", "workflow_id": "smoke", "shared_only": true}, true)
	oldView, _ = old["result"].(map[string]any)
	if code != http.StatusOK || oldView["state"] != "legacy_completed" || oldView["messages"] != nil || backend.submits != 1 {
		t.Fatalf("legacy replay leaked: %d %#v", code, oldView)
	}
}

func TestDirectComfyStatusDistinguishesSavedAndLiveState(t *testing.T) {
	f, registration := comfyDeploymentFixture(t)
	if code, out := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", registration), true); code != http.StatusOK {
		t.Fatalf("configure deployment: %d %#v", code, out)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	backend := &syntheticLocalComfy{root: registration.Workflows, fish: record.FishID}
	setUpLocalComfyChat(t, f, backend)
	const route = "/api/local/project-tools/comfyui/action"
	code, out := f.request("POST", route, map[string]any{"request_id": "run-original", "action": "run", "workflow_id": "smoke", "inputs": map[string]any{"width": 48}}, true)
	if code != http.StatusOK {
		t.Fatalf("submit fixture: %d %#v", code, out)
	}
	id := out["result"].(map[string]any)["job_id"]
	f.handler.chat.turn.Lock()
	defer f.handler.chat.turn.Unlock()
	for i, tc := range []struct {
		live   bool
		remote comfyui.State
		want   string
		reason string
	}{
		{true, comfyui.Pending, "queued", ""},
		{true, comfyui.Running, "running", ""},
		{false, comfyui.Running, "needs_review", "original_backend_not_running"},
		{true, comfyui.Unknown, "needs_review", "original_prompt_not_found"},
		{true, comfyui.Completed, "finalizing", ""},
	} {
		backend.running, backend.state = tc.live, tc.remote
		code, out = f.request("POST", route, map[string]any{"request_id": fmt.Sprintf("check-live-%d", i), "action": "job", "job_id": id}, true)
		if code != http.StatusOK {
			t.Fatalf("read original job: %d %#v", code, out)
		}
		view := out["result"].(map[string]any)
		if reason, _ := view["reason"].(string); view["state"] != tc.want || reason != tc.reason || tc.want == "needs_review" && view["persisted_state"] != "running" {
			t.Fatalf("wanted %s (%s), got %#v", tc.want, tc.reason, view)
		}
	}
	if backend.submits != 1 || backend.starts != 1 || backend.fetches != 0 {
		t.Fatalf("read-only status caused new job effects: %+v", backend)
	}
}

func TestDirectComfyHistoryPages(t *testing.T) {
	f := localComfyFixture(t)
	_, identity, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeLocalComfyChatWorkflow(t, root)
	backend := &syntheticLocalComfy{root: root, fish: identity.Account}
	setUpLocalComfyChat(t, f, backend)
	host, err := f.handler.chat.projectTools.forFish(identity.Account)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := host.store.Installed(t.Context(), localComfyPackage)
	if err != nil {
		t.Fatal(err)
	}
	conf, err := host.store.Configuration(t.Context(), localComfyPackage)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	var foreign string
	for i := 0; i < 106; i++ {
		args := localComfyJobInput{VideoOutput: i != 6, Title: "sensitive"}
		if i == 7 {
			args.WechatScope = strings.Repeat("b", 64)
		}
		raw, _ := json.Marshal(args)
		job, created, err := host.store.CreateJob(t.Context(), pluginhost.Job{
			Plugin: localComfyPackage, Version: installed.Package.Version, PackageDigest: installed.Digest, ConfigRevision: strconv.Itoa(conf.Revision),
			Tool: localComfyCapability, Arguments: raw, Context: pluginhost.Invocation{Account: identity.Account, Thread: identity.Thread, Requester: identity.Sender, Purpose: "synthetic", RequestKey: fmt.Sprintf("test-%d", i)},
		})
		if err != nil || !created {
			t.Fatal(i, err)
		}
		if i == 7 {
			foreign = job.ID
		} else if i != 6 {
			ids = append(ids, job.ID)
		}
	}
	const route = "/api/local/project-tools/comfyui/action"
	read := func(limit int, before string, want int) map[string]any {
		t.Helper()
		code, response := f.request("POST", route, map[string]any{"request_id": "comfy-history", "action": "jobs", "limit": limit, "before_job_id": before, "history_only": true, "video_only": true}, true)
		if code != want || strings.Contains(fmt.Sprint(response), "sensitive") {
			t.Fatal(code, response)
		}
		v, _ := response["result"].(map[string]any)
		return v
	}
	first := read(101, "", 200)
	items := first["recent_jobs"].([]any)
	if len(items) != 101 || first["has_more"] != true || first["next_before_job_id"] != ids[3] || first["job_id"] != nil {
		t.Fatal("invalid first page", len(items))
	}
	second := read(101, ids[3], 200)
	items = append(items, second["recent_jobs"].([]any)...)
	if len(items) != len(ids) || second["has_more"] != false {
		t.Fatal("incomplete page", len(items))
	}
	for i, row := range items {
		if row.(map[string]any)["job_id"] != ids[len(ids)-1-i] {
			t.Fatal("incorrect order", i)
		}
	}
	read(1, foreign, 409)
	read(-1, "", 400)
	if backend.submits != 0 || backend.cancels != 0 || backend.running {
		t.Fatal("history started backend")
	}
}

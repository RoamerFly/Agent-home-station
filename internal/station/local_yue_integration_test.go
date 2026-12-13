package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/fishidentity"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/stationyue"
)

type syntheticYuE struct {
	deploy      localYuEDeployment
	ref         comfyui.JobRef
	state       comfyui.State
	flac        comfyui.FLAC
	wav         []byte
	running     bool
	lost        bool
	starts      int
	submits     int
	uploads     int
	fetches     int
	cancels     int
	stops       int
	deferCancel bool
	afterUpload func()
}

func (s *syntheticYuE) Info(context.Context, string) (localYuEDeployment, error) {
	return s.deploy, nil
}
func (s *syntheticYuE) Use(_ context.Context, _, binding string, start bool, fn func(localComfyAudioClient) error) error {
	if binding != s.deploy.Binding {
		return errors.New("wrong fixture binding")
	}
	if !s.running && start {
		s.running = true
		s.starts++
	}
	if !s.running {
		return errLocalComfyNotRunning
	}
	return fn(s)
}
func (s *syntheticYuE) Stop(context.Context) error {
	s.running = false
	s.stops++
	return nil
}
func (s *syntheticYuE) Close(ctx context.Context) error { return s.Stop(ctx) }
func (s *syntheticYuE) Check(context.Context) error     { return nil }
func (s *syntheticYuE) MarkSettled(context.Context, comfyui.JobRef) error {
	return nil
}
func (s *syntheticYuE) Status(context.Context, comfyui.JobRef) (comfyui.JobStatus, error) {
	return comfyui.JobStatus{}, errors.New("unexpected image status")
}
func (s *syntheticYuE) FetchPNG(context.Context, comfyui.JobRef, int) (comfyui.Image, error) {
	return comfyui.Image{}, errors.New("unexpected PNG")
}
func (s *syntheticYuE) UploadWAV(_ context.Context, ref comfyui.JobRef, raw []byte) (string, error) {
	s.uploads++
	if s.afterUpload != nil {
		s.afterUpload()
	}
	if !bytes.Equal(raw, s.wav) {
		return "", errors.New("wrong reference WAV")
	}
	return comfyui.ReferenceWAVName(ref)
}
func (s *syntheticYuE) Submit(_ context.Context, prepared comfyui.Prepared) error {
	s.submits++
	s.ref, s.state = prepared.Ref(), comfyui.Running
	if s.lost {
		s.lost = false
		return comfyui.ErrSubmissionUnknown
	}
	return nil
}
func (s *syntheticYuE) AudioStatus(_ context.Context, ref comfyui.JobRef) (comfyui.AudioStatus, error) {
	if ref != s.ref {
		return comfyui.AudioStatus{}, errors.New("queried wrong original job")
	}
	return comfyui.AudioStatus{State: s.state, AudioCount: 1}, nil
}
func (s *syntheticYuE) FetchFLAC(_ context.Context, ref comfyui.JobRef) (comfyui.FLAC, error) {
	s.fetches++
	if ref != s.ref || s.state != comfyui.Completed {
		return comfyui.FLAC{}, errors.New("fetched wrong original job")
	}
	return s.flac, nil
}
func (s *syntheticYuE) Cancel(_ context.Context, ref comfyui.JobRef) (bool, error) {
	if ref != s.ref {
		return false, errors.New("cancelled wrong original job")
	}
	s.cancels++
	if s.deferCancel {
		return false, nil
	}
	// Simulate a completion arriving just as cancellation is dispatched.
	s.state = comfyui.Completed
	return true, nil
}

func (s *syntheticYuE) YuERequiredNodeSchemas(context.Context) (json.RawMessage, error) {
	bounds := func(kind string, min, max float64) []any {
		return []any{kind, map[string]float64{"min": min, "max": max}}
	}
	semantic := map[string]any{"max_duration": bounds("FLOAT", .04, 900), "temperature": bounds("FLOAT", 0, 5),
		"top_p": bounds("FLOAT", .01, 1), "top_k": bounds("INT", 1, 32768), "repetition_penalty": bounds("FLOAT", .01, 10)}
	score := map[string]any{"max_abc_tokens": bounds("INT", 1, 30000), "temperature": bounds("FLOAT", 0, 5),
		"top_p": bounds("FLOAT", .01, 1), "top_k": bounds("INT", 1, 32768), "repetition_penalty": bounds("FLOAT", .01, 10),
		"penalty_window": bounds("INT", 0, 1000)}
	render := map[string]any{"steps": bounds("INT", 1, 100), "cfg": bounds("FLOAT", 0, 100), "denoise": bounds("FLOAT", 0, 1),
		"sampler_name": []any{[]string{"dpm_2"}}, "scheduler": []any{[]string{"sgm_uniform"}}}
	return json.Marshal(map[string]any{
		"YuE2GenerateMusic": map[string]any{"input": map[string]any{"required": semantic, "optional": map[string]any{"cfg_scale": bounds("FLOAT", 0, 100)}}},
		"YuE2GenerateABC":   map[string]any{"input": map[string]any{"required": score}},
		"KSampler":          map[string]any{"input": map[string]any{"required": render}},
	})
}

func yuEChatCall(t *testing.T, f *localHomeFixture, id, tool string, input map[string]any) string {
	t.Helper()
	var seen string
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		called := false
		return localModelFunc(func(_ context.Context, system string, turns []map[string]string) (string, error) {
			if !called {
				called = true
				if !strings.Contains(system, tool) {
					return "", errors.New("YuE tool missing from schema")
				}
				return localToolCall(tool, input), nil
			}
			seen = localModelHistory(turns)
			return `{"action":"reply","messages":["已检查 YuE 任务。"]}`, nil
		}), nil
	}
	if code, out := localChatSend(f, id, "处理合成音乐任务"); code != http.StatusOK || out["status"] != "completed" || seen == "" {
		t.Fatalf("YuE chat: %d %#v", code, out)
	}
	return seen
}

func syntheticYuEBackend(t *testing.T) *syntheticYuE {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("local FFmpeg not installed")
	}
	ffmpeg, err = filepath.Abs(ffmpeg)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "fixture.flac")
	if output, err := exec.Command(ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=8000:duration=1", "-c:a", "flac", file).CombinedOutput(); err != nil {
		t.Fatalf("synthetic FLAC: %v %.200s", err, output)
	}
	flac, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	workflowDir, _ := filepath.Abs(filepath.Join("..", "..", "components", "yue2", "app", "workflows_api"))
	pins := map[stationyue.Mode]string{}
	for mode, name := range map[stationyue.Mode]string{stationyue.ModeOriginal: "audio_yue2_text_to_music.json", stationyue.ModeCover: "audio_yue2_music_cover.json"} {
		raw, err := os.ReadFile(filepath.Join(workflowDir, name))
		if err != nil {
			t.Fatal(err)
		}
		pins[mode] = sha256Hex(raw)
	}
	return &syntheticYuE{deploy: localYuEDeployment{Binding: strings.Repeat("b", 64), WorkflowRoot: workflowDir, FFmpegPath: ffmpeg, Pins: pins},
		flac: comfyui.FLAC{Data: flac, SHA256: sha256Hex(flac), Filename: "song_00001.flac"}, wav: syntheticMonoWAV(t, 8000, 8000), lost: true}
}

func TestLocalYuECreatorAuthority(t *testing.T) {
	backend := syntheticYuEBackend(t)
	backend.lost = false
	f, speech := installSyntheticLocalTTS(t, registeredCreatorFixture(t, "bilibili", "douyin"))
	speech.wav = backend.wav
	f.handler.chat.projectTools.yue = backend
	installAudioFixture(t, f, localYuEPackage)
	bili := creatorDirectoryTools(t, f, "bilibili", "yue-bili")
	dy := creatorDirectoryTools(t, f, "douyin", "yue-dy")
	main := noticeToolSet(t, f, "yue-main", true)
	wav := localWorkspaceToolCall(t, bili, localTTSStartTool, speechFixtureRequest())
	var input struct {
		ID string `json:"artifact_id"`
	}
	if json.Unmarshal([]byte(wav), &input) != nil || input.ID == "" {
		t.Fatal(wav)
	}
	cover := map[string]any{"mode": "cover", "style": "folk", "lyrics": "test", "duration_seconds": 1, "reference_artifact_id": input.ID}
	denyDirectoryCall(t, dy, localYuEStartTool, cover)
	raw := localWorkspaceToolCall(t, bili, localYuEStartTool, cover)
	var job struct {
		ID string `json:"job_id"`
	}
	if json.Unmarshal([]byte(raw), &job) != nil || job.ID == "" || backend.submits != 1 || backend.uploads != 1 {
		t.Fatal(raw)
	}
	op := bili.run.Operations[len(bili.run.Operations)-1]
	status := map[string]any{"job_id": job.ID, "action": "status"}
	cancel := map[string]any{"job_id": job.ID, "action": "cancel"}
	for _, other := range []*localToolSet{main, dy} {
		denyDirectoryCall(t, other, localYuEJobTool, status)
		denyDirectoryCall(t, other, localYuEJobTool, cancel)
		g, err := other.access.resolve()
		if err != nil || other.checkpointView(op, g)["state"] != "needs_review" {
			t.Fatal("cross-conversation checkpoint", err)
		}
	}
	if backend.cancels != 0 || backend.fetches != 0 {
		t.Fatal("foreign task reached backend")
	}
	if _, err := bili.projectFollowupJob(t.Context(), localYuEJobTool, job.ID); err != nil {
		t.Fatal(err)
	}
	next := creatorDirectoryTools(t, f, "bilibili", "yue-bili-next")
	if got := localWorkspaceToolCall(t, next, localYuEJobTool, status); !strings.Contains(got, job.ID) {
		t.Fatal(got)
	}
	backend.deploy.Running = true
	if err := next.ValidateGenerationSources(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := backend.deploy.Binding
	backend.deploy.Binding = strings.Repeat("a", 64)
	if next.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("deployment replacement not detected")
	}
	denyDirectoryCall(t, creatorDirectoryTools(t, f, "bilibili", "yue-changed"), localYuEJobTool, status)
	backend.deploy.Binding = original
	audioConsent(t, f, false)
	if _, err := bili.projectFollowupJob(t.Context(), localYuEJobTool, job.ID); err == nil {
		t.Fatal("followup after revocation")
	}
	fresh := creatorDirectoryTools(t, f, "bilibili", "yue-bili-control")
	denyDirectoryCall(t, fresh, localYuEJobTool, status)
	denyDirectoryCall(t, fresh, localYuEStartTool, cover)
	got := localWorkspaceToolCall(t, fresh, localYuEJobTool, cancel)
	var control map[string]any
	if json.Unmarshal([]byte(got), &control) != nil || len(control) != 2 || control["state"] != "cancelled" || backend.fetches != 0 || backend.cancels != 1 {
		t.Fatal(got)
	}
	audioConsent(t, f, true)
	if next.ValidateGenerationSources(t.Context()) == nil || backend.submits != 1 {
		t.Fatal("stale generation revived")
	}
}

func TestLocalYuEChatClaimRecoveryCancellationAndDownload(t *testing.T) {
	backend := syntheticYuEBackend(t)
	flac := backend.flac.Data
	f := localChatFixture(t)
	catalog, _ := filepath.Abs(filepath.Join("..", "..", "plugins"))
	f.handler.chat.projectTools.options.CatalogDirectory = catalog
	f.handler.chat.projectTools.yue = backend
	const route = "/api/local/project-tools/yue"
	if code, _ := f.request("PUT", route, map[string]any{"action": "install"}, true); code != http.StatusBadRequest {
		t.Fatalf("YuE installed without approval: %d", code)
	}
	if code, out := f.request("PUT", route, map[string]any{"action": "install", "approve_artifacts": true}, true); code != http.StatusOK {
		t.Fatalf("install YuE: %d %#v", code, out)
	}
	installed := localProjectToolByID(t, f, localYuEPackage)
	if code, out := f.request("PUT", route, map[string]any{"action": "enable", "revision": localProjectToolRevision(t, installed)}, true); code != http.StatusOK {
		t.Fatalf("enable YuE: %d %#v", code, out)
	}
	if backend.starts != 0 {
		t.Fatal("enabling should be on demand")
	}
	_, home := f.request("GET", "/api/local/home", nil, true)
	const referenceFile = "Project Tools/synthetic-yue.wav"
	if err := os.WriteFile(filepath.Join(home["directory"].(string), referenceFile), backend.wav, 0600); err != nil {
		t.Fatal(err)
	}
	code, registered := f.request("POST", "/api/local/artifacts", map[string]string{
		"path": referenceFile, "expected_sha256": sha256Hex(backend.wav), "request_key": "yue-reference-fixture",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("reference registration: %d %#v", code, registered)
	}
	referenceID := registered["artifact_id"].(string)
	submit := map[string]any{"mode": "cover", "style": "folk", "lyrics": "[verse]\nTest.", "duration_seconds": 1, "reference_artifact_id": referenceID}
	jobPattern := regexp.MustCompile(`job_id[^a-f0-9]+([a-f0-9]{64})`)
	match := jobPattern.FindStringSubmatch(yuEChatCall(t, f, "yue-submit", localYuEStartTool, submit))
	if len(match) != 2 || backend.submits != 1 || backend.uploads != 1 {
		t.Fatalf("submission receipts: %v submits=%d uploads=%d", match, backend.submits, backend.uploads)
	}
	jobID := match[1]
	fish, _, err := fishidentity.New(f.handler.home.dataDir).Bindings()
	if err != nil {
		t.Fatal(err)
	}
	host, err := f.handler.chat.projectTools.forFish(fish)
	if err != nil {
		t.Fatal(err)
	}
	job, err := host.store.Job(context.Background(), jobID)
	var receipt localYuESubmission
	if err != nil || job.State != "needs_review" || json.Unmarshal(job.Submission, &receipt) != nil ||
		receipt.Effective.ReferenceSHA256 != sha256Hex(backend.wav) || receipt.Effective.DurationSeconds != 1 {
		t.Fatalf("effective recipe missing after lost submission: %+v %v", receipt, err)
	}
	if code, result := localChatSend(f, "yue-submit", "处理合成音乐任务"); code != http.StatusOK || result["reused"] != true || backend.submits != 1 {
		t.Fatalf("duplicate request: %d %#v submits=%d", code, result, backend.submits)
	}
	backend.state = comfyui.Completed
	history := yuEChatCall(t, f, "yue-status", localYuEJobTool, map[string]any{"job_id": jobID, "action": "status"})
	artifacts := regexp.MustCompile(`work-[a-f0-9]{64}`).FindAllString(history, -1)
	var downloaded string
	for _, id := range artifacts {
		if id != referenceID {
			downloaded = id
		}
	}
	if downloaded == "" || !bytes.Equal(localArtifactDownload(t, f, downloaded), flac) {
		t.Fatal("verified FLAC missing from local chat download")
	}
	tools := projectFollowupFixtureTools(t, f, "yue-submit")
	view, waiting, err := tools.projectFollowupStatus(t.Context(), localYuEJobTool, jobID)
	if err != nil || waiting || view["state"] != "completed" || view["artifact_id"] != downloaded {
		t.Fatal("YuE background read did not reuse the verified output", view, waiting, err)
	}
	match = jobPattern.FindStringSubmatch(yuEChatCall(t, f, "yue-second", localYuEStartTool, map[string]any{
		"mode": "original", "style": "folk", "lyrics": "test", "duration_seconds": 1,
	}))
	if len(match) != 2 {
		t.Fatal("second job missing")
	}
	before := backend.fetches
	yuEChatCall(t, f, "yue-cancel", localYuEJobTool, map[string]any{"job_id": match[1], "action": "cancel"})
	cancelled, err := host.store.Job(context.Background(), match[1])
	if err != nil || !cancelled.CancelRequested || cancelled.State != "cancelled" || len(cancelled.Artifacts) != 0 || backend.cancels != 1 || backend.fetches != before {
		t.Fatalf("late result escaped cancellation: %+v %v", cancelled, err)
	}
	beforeSubmits := backend.submits
	badRecipe := yuEChatCall(t, f, "yue-invalid-recipe", localYuEStartTool, map[string]any{
		"mode": "original", "style": "folk", "lyrics": "test", "duration_seconds": 901,
	})
	match = jobPattern.FindStringSubmatch(badRecipe)
	if len(match) != 2 || !strings.Contains(badRecipe, "recipe_validation_failed") {
		t.Fatal("invalid recipe did not return its job and preparation error")
	}
	failed, err := host.store.Job(context.Background(), match[1])
	if err != nil || failed.State != "failed" || failed.Diagnostic == nil || failed.Diagnostic.Code != "recipe_validation_failed" || backend.submits != beforeSubmits {
		t.Fatalf("invalid recipe was not closed before dispatch: %+v %v", failed, err)
	}
	// The shared music operation accepts only a recipe and optional audio. Its
	// caller, rather than the backend, owns any message provenance and delivery.
	publicID := strings.Repeat("a", 64)
	publicRequest := stationyue.Request{Mode: stationyue.ModeOriginal, Style: "folk", Lyrics: "test", DurationSeconds: 1, Seed: 7}
	publicDeploy, publicSubmission, err := f.handler.chat.projectTools.submitPublicYuE(t.Context(), fish, publicID, publicRequest, nil, func() bool { return true })
	wantPublicRef, _ := comfyui.NewJobRef(publicID, localYuESaveNode)
	if err != nil || publicDeploy.Binding != backend.deploy.Binding || publicSubmission.Effective.Seed != 7 || backend.ref != wantPublicRef || backend.submits != beforeSubmits+1 {
		t.Fatalf("pure YuE submission: deploy=%s submission=%+v err=%v ref=%+v submits=%d", publicDeploy.Binding, publicSubmission, err, backend.ref, backend.submits)
	}
	publicRequest.Mode = stationyue.ModeCover
	publicID = strings.Repeat("c", 64)
	_, publicSubmission, err = f.handler.chat.projectTools.submitPublicYuE(t.Context(), fish, publicID, publicRequest, backend.wav, func() bool { return true })
	if err != nil || publicSubmission.Effective.ReferenceSHA256 != sha256Hex(backend.wav) || backend.uploads != 2 || backend.submits != beforeSubmits+2 {
		t.Fatalf("pure YuE cover submission: submission=%+v err=%v uploads=%d submits=%d", publicSubmission, err, backend.uploads, backend.submits)
	}
	backend.state = comfyui.Completed
	status, publicProduct, err := f.handler.chat.projectTools.publicYuEStatus(t.Context(), fish, backend.deploy.Binding, publicID, publicSubmission, func() bool { return true })
	if err != nil || status.State != comfyui.Completed || !bytes.Equal(publicProduct.FLAC.Data, flac) || publicProduct.Evidence.SHA256 != sha256Hex(flac) || !publicProduct.Duration.Accepted {
		t.Fatalf("pure YuE verified result: status=%+v product=%+v err=%v", status, publicProduct.Evidence, err)
	}
	backend.flac.SHA256 = strings.Repeat("0", 64)
	_, rejectedProduct, err := f.handler.chat.projectTools.publicYuEStatus(t.Context(), fish, backend.deploy.Binding, publicID, publicSubmission, func() bool { return true })
	if err == nil || len(rejectedProduct.FLAC.Data) != 0 {
		t.Fatalf("unverified FLAC escaped the workstation: product=%+v err=%v", rejectedProduct.Evidence, err)
	}
	backend.flac.SHA256 = sha256Hex(flac)
	token := filepath.Join(t.TempDir(), "native-token")
	if err := os.WriteFile(token, []byte("synthetic-token"), 0600); err != nil {
		t.Fatal(err)
	}
	uploads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil || !bytes.Equal(data, flac) || header.Filename != "大肥鱼作品.flac" {
			t.Errorf("YuE upload mismatch: %v %q", err, header.Filename)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		uploads++
		fmt.Fprintf(w, `{"id":"synthetic-yue-upload","name":%q,"byteLength":%d,"sha256":"%s"}`, header.Filename, len(data), sha256Hex(data))
	}))
	defer server.Close()
	native, err := linuxnative.New(linuxnative.Config{URL: server.URL, TokenFile: token, Account: "synthetic-account"})
	if err != nil {
		t.Fatal(err)
	}
	memory, err := companion.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer memory.Close()
	now := time.Now().UTC()
	in := companion.Input{Channel: "wechat", Account: native.Account(), Thread: "test@chatroom", Sender: "owner", TraceID: "synthetic-yue-message",
		Text: "请生成原创歌曲", MessageTime: now.Format(time.RFC3339Nano), Mode: "direct", Directed: true}
	in.Source = &companion.SourceRef{InstanceID: memory.SourceInstanceID(), MessageID: in.TraceID, Account: in.Account,
		Thread: in.Thread, Sender: in.Sender, OccurredAt: in.MessageTime}
	config := companion.Defaults()
	config.Permissions.Remember = true
	if err := memory.Observe(in, config, now); err != nil {
		t.Fatal(err)
	}
	in.Source, _ = memory.SourceForInput(in)
	if in.Source == nil {
		t.Fatal("synthetic WeChat source not observed")
	}
	app := &stationAttachmentTools{native: native, store: memory, dir: t.TempDir(), grants: map[string]time.Time{in.Thread: now.Add(-time.Minute)}, replies: map[string]time.Time{in.Thread: now.Add(-time.Minute)},
		blocked: func() bool { return false }, projects: f.handler.chat.projectTools, yueMu: new(sync.Mutex),
		projectOwnerAllowed: func(current companion.Input) bool { return current.Sender == in.Sender }}
	app.SetTrace(in)
	listed, err := app.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seenGenerate, seenJob := false, false
	for _, item := range listed {
		seenGenerate = seenGenerate || item.Name == localYuEStartTool
		seenJob = seenJob || item.Name == localYuEJobTool
	}
	if !seenGenerate || !seenJob {
		t.Fatal("WeChat did not discover both workstation YuE operations")
	}
	appRequest := []byte(`{"mode":"original","style":"folk","lyrics":"test","duration_seconds":1}`)
	appResult, err := app.Call(t.Context(), localYuEStartTool, appRequest)
	var appQueued struct {
		JobID string `json:"job_id"`
		State string `json:"state"`
	}
	if err != nil || json.Unmarshal([]byte(appResult), &appQueued) != nil || appQueued.State != "queued" {
		t.Fatalf("WeChat YuE submit: %s %v", appResult, err)
	}
	beforeRepeat := backend.submits
	if _, err := app.Call(t.Context(), localYuEStartTool, appRequest); err != nil || backend.submits != beforeRepeat {
		t.Fatalf("WeChat YuE repeated submission: %v submits=%d", err, backend.submits)
	}
	backend.state = comfyui.Completed
	statusArgs, _ := json.Marshal(map[string]string{"job_id": appQueued.JobID, "action": "status"})
	appResult, err = app.Call(t.Context(), localYuEJobTool, statusArgs)
	var completed struct {
		State string                     `json:"state"`
		Media []companion.GeneratedMedia `json:"media"`
	}
	if err != nil || json.Unmarshal([]byte(appResult), &completed) != nil || completed.State != "completed" || len(completed.Media) != 1 {
		t.Fatalf("WeChat YuE result: %s %v", appResult, err)
	}
	if _, ok := app.Media(completed.Media[0].ID); !ok {
		t.Fatal("WeChat YuE product not visible to its original owner")
	}
	if upload, err := app.stageReply(t.Context(), in, "file", completed.Media[0].AssetID); err != nil || upload != "synthetic-yue-upload" || uploads != 1 {
		t.Fatalf("WeChat YuE FLAC upload: %q %v uploads=%d", upload, err, uploads)
	}
	other := in
	other.Sender = "other"
	if app.canSubmitMedia(t.Context(), other, "file", completed.Media[0].AssetID) {
		t.Fatal("another sender could reuse YuE product")
	}
	coverRequest, _ := json.Marshal(map[string]any{"mode": "cover", "style": "folk", "lyrics": "test", "duration_seconds": 1, "reference_artifact_id": referenceID})
	beforeCover := backend.submits
	coverResult, err := app.Call(t.Context(), localYuEStartTool, coverRequest)
	if err != nil || !strings.Contains(coverResult, `"state":"queued"`) || backend.submits != beforeCover+1 || backend.uploads != 3 {
		t.Fatalf("WeChat YuE cover: %s %v submits=%d uploads=%d", coverResult, err, backend.submits, backend.uploads)
	}
	var coverQueued struct {
		JobID string `json:"job_id"`
	}
	if json.Unmarshal([]byte(coverResult), &coverQueued) != nil || coverQueued.JobID == "" {
		t.Fatal("cover job ID missing")
	}
	cancelArgs, _ := json.Marshal(map[string]string{"job_id": coverQueued.JobID, "action": "cancel"})
	saved, err := app.readYuEJob(coverQueued.JobID)
	if err != nil || saved.Reference == nil || saved.Reference.ID != referenceID {
		t.Fatal("missing cover provenance", err)
	}
	unproven := saved
	unproven.Reference = nil
	if err := app.writeYuEJob(unproven, nil); err != nil {
		t.Fatal(err)
	}
	app.SetTrace(in)
	if out, err := app.Call(t.Context(), localYuEStartTool, coverRequest); err == nil || out != "" || backend.submits != beforeCover+1 {
		t.Fatal("replayed unproven cover", out, err)
	}
	if err := app.writeYuEJob(saved, nil); err != nil {
		t.Fatal(err)
	}
	backend.deferCancel = true
	cancelResult, err := app.Call(t.Context(), localYuEJobTool, cancelArgs)
	if err != nil || !strings.Contains(cancelResult, `"state":"cancelling"`) {
		t.Fatal("unconfirmed cancellation", cancelResult, err)
	}
	backend.state = comfyui.Completed
	beforeFetch := backend.fetches
	app.SetTrace(in)
	coverStatus, _ := json.Marshal(map[string]string{"job_id": coverQueued.JobID, "action": "status"})
	cancelResult, err = app.Call(t.Context(), localYuEJobTool, coverStatus)
	if err != nil || !strings.Contains(cancelResult, `"state":"cancelled"`) || backend.cancels != 2 || backend.fetches != beforeFetch {
		t.Fatalf("WeChat YuE cancellation: %s %v cancels=%d", cancelResult, err, backend.cancels)
	}
	if _, err := app.Call(t.Context(), localYuEJobTool, statusArgs); err != nil {
		t.Fatalf("completed original job lost after cancelling cover: %v", err)
	}
	readGrant := app.grants[in.Thread]
	app.grants[in.Thread] = readGrant.Add(time.Second)
	if app.ValidateGenerationSources(t.Context()) == nil || app.canSubmitMedia(t.Context(), in, "file", completed.Media[0].AssetID) {
		t.Fatal("old media after grant change")
	}
	app.SetTrace(in)
	if out, err := app.Call(t.Context(), localYuEJobTool, statusArgs); err == nil || out != "" {
		t.Fatal("old status after grant change", out, err)
	}
	app.grants[in.Thread] = readGrant
	backend.afterUpload = func() { delete(app.grants, in.Thread) }
	if out, err := app.Call(t.Context(), localYuEStartTool, bytes.ReplaceAll(coverRequest, []byte("folk"), []byte("pop"))); err == nil || out != "" || backend.submits != beforeCover+1 {
		t.Fatal("dispatch after upload revocation", out, err)
	}
	app.grants[in.Thread] = readGrant
	app.SetTrace(in)
	if _, err := app.Call(t.Context(), localYuEJobTool, statusArgs); err != nil {
		t.Fatal(err)
	}
	enabled := localProjectToolByID(t, f, localYuEPackage)
	if code, out := f.request("PUT", route, map[string]any{"action": "disable", "revision": localProjectToolRevision(t, enabled)}, true); code != http.StatusOK || backend.stops != 1 {
		t.Fatalf("disable YuE: %d %#v", code, out)
	}
	if _, _, err := f.handler.chat.projectTools.submitPublicYuE(t.Context(), fish, strings.Repeat("d", 64), publicRequest, backend.wav, func() bool { return true }); err == nil || backend.submits != beforeSubmits+4 {
		t.Fatalf("disabled workstation YuE accepted a new public request: err=%v submits=%d", err, backend.submits)
	}
	if _, ok := app.Media(completed.Media[0].ID); ok || app.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("disabled YuE retained delivery authority")
	}
	app.SetTrace(in)
	listed, err = app.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range listed {
		if item.Name == localYuEStartTool || item.Name == localYuEJobTool {
			t.Fatal("disabled workstation YuE remained in WeChat tool list")
		}
	}
	if !bytes.Equal(localArtifactDownload(t, f, downloaded), flac) {
		t.Fatal("disable changed previously verified song")
	}
}

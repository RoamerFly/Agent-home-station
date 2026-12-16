package station

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
)

func audioConsent(t *testing.T, f *localHomeFixture, enabled bool) {
	t.Helper()
	store := f.handler.chat.grants
	grants := store.View()
	grants.Media = enabled
	if _, err := store.Save(grants); err != nil {
		t.Fatal(err)
	}
}

func speechFixtureRequest() map[string]any {
	return map[string]any{"voice_id": "fixture-voice", "text": "A synthetic test.", "speed": 0.8, "text_language": "en"}
}

func TestLocalAudioGrantAndVoiceEvidence(t *testing.T) {
	f, backend := newLocalTTSFixture(t)
	ctx := t.Context()
	user := noticeToolSet(t, f, "voice-evidence", true)
	localWorkspaceToolCall(t, user, localTTSVoicesTool, map[string]any{})
	backend.defaultVoiceID = backend.voice.ID
	if user.ValidateGenerationSources(ctx) == nil {
		t.Fatal("stale default voice")
	}
	public := noticeToolSet(t, f, "voice-public", true)
	public.publicUseOnly = true
	localWorkspaceToolCall(t, public, localTTSVoicesTool, map[string]any{})
	denyDirectoryCall(t, public, localTTSStartTool, speechFixtureRequest())
	stale := noticeToolSet(t, f, "voice-stale", true)
	audioConsent(t, f, false)
	if public.ValidateGenerationSources(ctx) == nil {
		t.Fatal("revoked public voice list")
	}
	for _, turn := range []*localToolSet{stale, noticeToolSet(t, f, "voice-disabled", true)} {
		denyDirectoryCall(t, turn, localTTSVoicesTool, map[string]any{})
		denyDirectoryCall(t, turn, localTTSStartTool, speechFixtureRequest())
	}
	audioConsent(t, f, true)
	denyDirectoryCall(t, stale, localTTSStartTool, speechFixtureRequest())
	if backend.calls.Load() != 0 {
		t.Fatal("revoked or public turn ran synthesis")
	}
}

func TestLocalAudioCreatorJobsAndArtifacts(t *testing.T) {
	f, backend := installSyntheticLocalTTS(t, registeredCreatorFixture(t, "bilibili", "douyin"))
	bili := creatorDirectoryTools(t, f, "bilibili", "speech-bili")
	dy := creatorDirectoryTools(t, f, "douyin", "speech-dy")
	main := noticeToolSet(t, f, "speech-main", true)
	raw := localWorkspaceToolCall(t, bili, localTTSStartTool, speechFixtureRequest())
	var result struct {
		Task     string `json:"task_id"`
		Artifact string `json:"artifact_id"`
	}
	if json.Unmarshal([]byte(raw), &result) != nil || result.Task == "" || result.Artifact == "" {
		t.Fatal(raw)
	}
	op := bili.run.Operations[0]
	for _, other := range []*localToolSet{main, dy} {
		for _, action := range []string{"status", "cancel"} {
			denyDirectoryCall(t, other, localTTSJobTool, map[string]any{"job_id": result.Task, "action": action})
		}
		g, err := other.access.resolve()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := other.access.home.artifacts.bindProjectArtifact(t.Context(), result.Artifact, other.access, g); err == nil {
			t.Fatal("cross-thread input accepted")
		}
		if v := other.checkpointView(op, g); v["state"] != "needs_review" {
			t.Fatal(v)
		}
	}
	next := creatorDirectoryTools(t, f, "bilibili", "speech-bili-next")
	if got := localWorkspaceToolCall(t, next, localTTSJobTool, map[string]any{"job_id": result.Task, "action": "status"}); !strings.Contains(got, result.Artifact) {
		t.Fatal(got)
	}
	if backend.calls.Load() != 1 {
		t.Fatal("job replayed")
	}
}

type revokeSpeechBackend struct {
	*syntheticLocalTTS
	revoke func()
}

func (b revokeSpeechBackend) Synthesize(ctx context.Context, fish, binding string, r localTTSRequest) (localTTSResult, error) {
	out, err := b.syntheticLocalTTS.Synthesize(ctx, fish, binding, r)
	b.revoke()
	return out, err
}

func TestLocalAudioRevokeDuringSpeech(t *testing.T) {
	f, backend := newLocalTTSFixture(t)
	f.handler.chat.projectTools.tts = revokeSpeechBackend{backend, func() { audioConsent(t, f, false) }}
	user := noticeToolSet(t, f, "voice-late", true)
	denyDirectoryCall(t, user, localTTSStartTool, speechFixtureRequest())
	host, err := user.projectTools.forFish(user.access.fishID)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := host.store.Jobs(t.Context(), localTTSPackage, 0, 5)
	if err != nil || len(jobs.Items) != 1 || jobs.Items[0].State != "cancelled" || len(jobs.Items[0].Artifacts) != 0 || backend.calls.Load() != 1 {
		t.Fatal("late output was not cancelled", err)
	}
}

func installAudioFixture(t *testing.T, f *localHomeFixture, pkg string) {
	t.Helper()
	route := "/api/local/project-tools/" + pkg
	if code, out := f.request("PUT", route, map[string]any{"action": "install", "approve_artifacts": true}, true); code != http.StatusOK {
		t.Fatal(code, out)
	}
	if code, out := f.request("PUT", route, map[string]any{"action": "enable", "revision": localProjectToolRevision(t, localProjectToolByID(t, f, pkg))}, true); code != http.StatusOK {
		t.Fatal(code, out)
	}
}

func TestLocalAudioCppReplayAndScope(t *testing.T) {
	f, _ := installSyntheticLocalTTS(t, registeredCreatorFixture(t, "bilibili", "douyin"))
	backend := &syntheticAudioCppBackend{WAV: syntheticMonoWAV(t, 8000, 8000), Transcription: "synthetic ASR"}
	f.handler.chat.projectTools.audio = backend
	installAudioFixture(t, f, localAudioCppPackage)
	tools := creatorDirectoryTools(t, f, "douyin", "cpp-speech")
	input := map[string]any{"text": "synthetic speech"}
	raw := localWorkspaceToolCall(t, tools, localAudioCppSynthesizeTool, input)
	var result struct {
		Artifact string `json:"artifact_id"`
	}
	if json.Unmarshal([]byte(raw), &result) != nil || result.Artifact == "" {
		t.Fatal(raw)
	}
	replay := localWorkspaceToolCall(t, tools, localAudioCppSynthesizeTool, input)
	if !strings.Contains(replay, result.Artifact) || !strings.Contains(replay, "recovered") || backend.Calls.Load() != 1 {
		t.Fatal(replay)
	}
	// Simulate an empty conversation checkpoint store with the same live
	// source guard and the original durable plugin job still present.
	original := tools.run
	tools.run = companion.NewGuardedToolRun(original.CheckSource)
	if result2 := localWorkspaceToolCall(t, tools, localAudioCppSynthesizeTool, input); !strings.Contains(result2, result.Artifact) || backend.Calls.Load() != 1 {
		t.Fatal(result2)
	}
	tools.run = original
	bili := creatorDirectoryTools(t, f, "bilibili", "cpp-other")
	g, err := bili.access.resolve()
	if err != nil {
		t.Fatal(err)
	}
	if v := bili.checkpointView(tools.run.Operations[0], g); v["state"] != "needs_review" {
		t.Fatal(v)
	}
	args := map[string]any{"artifact_id": result.Artifact}
	denyDirectoryCall(t, bili, localAudioCppTranscribeTool, args)
	if got := localWorkspaceToolCall(t, tools, localAudioCppTranscribeTool, args); !strings.Contains(got, backend.Transcription) {
		t.Fatal(got)
	}
	audioConsent(t, f, false)
	denyDirectoryCall(t, tools, localAudioCppTranscribeTool, args)
	if backend.TranscribeCalls.Load() != 1 {
		t.Fatal("transcription escaped scope")
	}
}

func TestLocalAudioCreatorRVCConversion(t *testing.T) {
	f, speech := installSyntheticLocalTTS(t, registeredCreatorFixture(t, "bilibili", "douyin"))
	speech.wav = syntheticMonoWAV(t, 8000, 8000)
	bili := creatorDirectoryTools(t, f, "bilibili", "rvc-bili")
	dy := creatorDirectoryTools(t, f, "douyin", "rvc-dy")
	backend := &fakeLocalRVCBackend{fish: bili.access.fishID, binding: "synthetic-rvc-binding",
		voice: localRVCVoice{ID: "private-test", Label: "合成测试声线"}, pin: localRVCVoicePin{Label: "合成测试声线", ConfigHash: strings.Repeat("a", 64), ModelHash: strings.Repeat("b", 64), IndexHash: strings.Repeat("c", 64), Device: "cpu"},
		source: speech.wav, output: speech.wav, remoteID: strings.Repeat("d", 32), title: "换声测试"}
	f.handler.chat.projectTools.rvc = backend
	installAudioFixture(t, f, localRVCPackage)
	raw := localWorkspaceToolCall(t, bili, localTTSStartTool, speechFixtureRequest())
	var wav struct {
		ID string `json:"artifact_id"`
	}
	if json.Unmarshal([]byte(raw), &wav) != nil || wav.ID == "" {
		t.Fatal(raw)
	}
	input := map[string]any{"artifact_id": wav.ID, "voice_profile_id": backend.voice.ID, "title": backend.title}
	denyDirectoryCall(t, dy, localRVCStartTool, input)
	raw = localWorkspaceToolCall(t, bili, localRVCStartTool, input)
	var job struct {
		ID string `json:"job_id"`
	}
	if json.Unmarshal([]byte(raw), &job) != nil || job.ID == "" {
		t.Fatal(raw)
	}
	for _, action := range []string{"status", "cancel", "resume"} {
		denyDirectoryCall(t, dy, localRVCJobTool, map[string]any{"job_id": job.ID, "action": action})
	}
	if backend.lookups != 0 || backend.submits != 1 {
		t.Fatal("foreign job reached backend")
	}
	if got := localWorkspaceToolCall(t, bili, localRVCStartTool, input); !strings.Contains(got, job.ID) || backend.submits != 1 {
		t.Fatal(got)
	}
	status := map[string]any{"job_id": job.ID, "action": "status"}
	got := localWorkspaceToolCall(t, bili, localRVCJobTool, status)
	if !strings.Contains(got, "artifact_id") {
		t.Fatal(got)
	}
	audioConsent(t, f, false)
	denyDirectoryCall(t, bili, localRVCJobTool, status)
	control := creatorDirectoryTools(t, f, "bilibili", "rvc-cancel-only")
	denyDirectoryCall(t, control, localRVCJobTool, status)
	cancel := map[string]any{"job_id": job.ID, "action": "cancel"}
	denyDirectoryCall(t, creatorDirectoryTools(t, f, "douyin", "rvc-deny-cancel"), localRVCJobTool, cancel)
	if value := localWorkspaceToolCall(t, control, localRVCJobTool, cancel); strings.Contains(value, "artifact") || !strings.Contains(value, job.ID) {
		t.Fatal(value)
	}
	if _, _, err := bili.projectFollowupStatus(t.Context(), localRVCJobTool, job.ID); err == nil {
		t.Fatal("revoked followup accepted")
	}
}

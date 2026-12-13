package station

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/pluginhost"
)

const (
	localAudioCppModelsTool     = "project_audio_cpp_models"
	localAudioCppSynthesizeTool = "project_audio_cpp_synthesize"
	localAudioCppTranscribeTool = "project_audio_cpp_transcribe"
)

func (t *localToolSet) localAudioCppTools(ctx context.Context) []mcptools.Tool {
	if t.projectTools == nil || t.projectTools.audio == nil || t.run == nil || !t.run.Tracked || t.access == nil {
		return nil
	}
	grant, err := t.access.resolve()
	if err != nil || !t.audioAllowed(ctx, localAudioCppModelsTool, grant) {
		return nil
	}
	host, err := t.projectTools.forFish(grant.FishID)
	if err != nil {
		return nil
	}
	if _, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localAudioCppPackage, capability: "audio-cpp.models"}); err != nil {
		return nil
	}
	info, err := t.projectTools.audio.Info(ctx, grant.FishID)
	if err != nil || info.Binding == "" {
		return nil
	}
	return []mcptools.Tool{
		mcptools.NewTool(localAudioCppModelsTool, "列出已登记的 audio.cpp 本机语音模型。", `{"type":"object","properties":{},"additionalProperties":false}`),
		mcptools.NewTool(localAudioCppSynthesizeTool, "使用本机 audio.cpp 生成 WAV 语音成品，不会发送。text 为正文，text_language 可留空。", `{"type":"object","properties":{"text":{"type":"string","maxLength":12000},"text_language":{"type":"string"}},"required":["text"],"additionalProperties":false}`),
		mcptools.NewTool(localAudioCppTranscribeTool, "用本机 audio.cpp 识别已登记的 WAV 成品。需要 artifact_id，不接受路径或任意字节。", `{"type":"object","properties":{"artifact_id":{"type":"string"}},"required":["artifact_id"],"additionalProperties":false}`),
	}
}

func (t *localToolSet) callLocalAudioCpp(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if t.projectTools == nil || t.projectTools.audio == nil || t.run == nil || !t.run.Tracked || t.access == nil {
		return "", errors.New("当前对话没有 audio.cpp 本机语音授权")
	}
	grant, err := t.access.resolve()
	if err != nil {
		return "", err
	}
	if !t.audioAllowed(ctx, name, grant) {
		return "", errAudioAccess
	}
	host, err := t.projectTools.forFish(grant.FishID)
	if err != nil {
		return "", err
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localAudioCppPackage, capability: nameToAudioCppCapability(name)})
	if err != nil {
		return "", err
	}
	info, err := t.projectTools.audio.Info(ctx, grant.FishID)
	if err != nil || info.Binding == "" {
		return "", errors.New("请先在项目工具中登记并启用 audio.cpp")
	}
	proof := audioProof(grant, name, installed, info)
	switch name {
	case localAudioCppModelsTool:
		if err := strictLocalMemoryDecode(raw, &struct{}{}); err != nil {
			return "", errors.New("模型列表不需要参数")
		}
		result, err := localProcessJSON(map[string]any{"models": info.Models, "backend": info.Backend, "version": info.Version})
		return t.audioResult(ctx, proof, result, err)
	case localAudioCppSynthesizeTool:
		var in struct {
			Text     string `json:"text"`
			Language string `json:"text_language,omitempty"`
		}
		if len(raw) > 80<<10 || strictLocalMemoryDecode(raw, &in) != nil || strings.TrimSpace(in.Text) == "" {
			return "", mcptools.ArgumentError("$.text", "请提供要生成的正文")
		}
		if len(in.Text) > localTTSTextLimit || !utf8.ValidString(in.Text) || strings.ContainsRune(in.Text, 0) {
			return "", mcptools.ArgumentError("$.text", "正文需要是有效 UTF-8 且不超过 12000 字节")
		}
		source, ok := t.artifactSource(grant)
		if !ok || !grant.ownsProjectSource(source) || t.checkProjectRequestMemory(ctx, t.traceID, source) != nil {
			return "", errors.New("本轮来源已变化")
		}
		op := companion.LocalToolCheckpoint{Tool: name, Grant: grant.projectJobAuthorization(), Key: localCheckpointKey(name, source.EventID, source.Revision, in)}
		result, err := t.dispatchCheckpointed(ctx, op, grant, func() (string, string, error) {
			job, created, err := t.createAudioCppJob(ctx, host, grant, installed, source, op, "audio-cpp.synthesize", info.Binding)
			if err != nil {
				return "", "", err
			}
			if !created {
				view, err := localProcessJSON(t.audioCppCheckpointView(op, grant))
				return view, "recorded", err
			}
			if !proof.current(ctx, t) {
				return "", "", cancelAudioCppJob(ctx, host, job)
			}
			request := localTTSRequest{VoiceID: "kokoro", Text: in.Text, Language: in.Language}
			result, runErr := t.projectTools.audio.Synthesize(ctx, grant.FishID, info.Binding, request)
			if runErr != nil {
				_, _ = host.store.FailJob(ctx, job.ID, job.Revision, json.RawMessage(`{"reason":"audio_cpp_synthesis_failed"}`))
				return "", "", runErr
			}
			if !proof.current(ctx, t) || t.checkProjectRequestMemory(ctx, t.traceID, source) != nil {
				return "", "", cancelAudioCppJob(ctx, host, job)
			}
			rate, seconds, wavErr := mediaspec.PCM16WAVInfo(result.WAV)
			if wavErr != nil || len(result.WAV) > localAudioCppMaxWAV || rate < 8000 || rate > 192000 || seconds <= 0 || result.VoiceID != request.VoiceID || result.Version != info.Binding {
				_, _ = host.store.FailJob(ctx, job.ID, job.Revision, json.RawMessage(`{"reason":"audio_cpp_receipt_invalid"}`))
				return "", "", errors.New("audio.cpp 语音回执与模型或音频不符")
			}
			artifact, pubErr := t.publishAudioCpp(ctx, grant, source, job.ID, result.WAV)
			if pubErr != nil {
				_, _ = host.store.FailJob(ctx, job.ID, job.Revision, json.RawMessage(`{"reason":"audio_cpp_artifact_registration_failed"}`))
				return "", "", pubErr
			}
			if !proof.current(ctx, t) || t.checkProjectRequestMemory(ctx, t.traceID, source) != nil {
				return "", "", cancelAudioCppJob(ctx, host, job)
			}

			receipt, _ := json.Marshal(map[string]any{"model": "kokoro", "sample_rate": rate, "duration_seconds": seconds, "sha256": artifact.SHA256, "bytes": artifact.Bytes})
			job, err = host.store.CompleteJob(ctx, job.ID, job.Revision, []string{artifact.ID}, receipt)
			if err != nil {
				return "", "", err
			}
			view, viewErr := localProcessJSON(t.localProjectResult(ctx, name, job))
			return view, "recorded", viewErr
		})
		return t.audioResult(ctx, proof, result, err)
	case localAudioCppTranscribeTool:
		var in struct {
			ArtifactID string `json:"artifact_id"`
		}
		if len(raw) > 16<<10 || strictLocalMemoryDecode(raw, &in) != nil || in.ArtifactID == "" {
			return "", mcptools.ArgumentError("$.artifact_id", "请提供已登记的 WAV 成品编号")
		}
		bound, err := t.access.home.artifacts.bindProjectArtifact(ctx, in.ArtifactID, t.access, grant)
		if err != nil {
			return "", err
		}
		file, err := t.access.home.artifacts.open(ctx, bound.artifact, func() bool { return t.access.current(grant) })
		if err != nil {
			return "", err
		}
		wav, readErr := io.ReadAll(io.LimitReader(file, localAudioCppMaxWAV+1))
		_ = file.Close()
		if readErr != nil || len(wav) > localAudioCppMaxWAV {
			return "", errors.New("音频成品无法读取")
		}
		proof.input = bound
		if !proof.current(ctx, t) {
			return "", errAudioAccess
		}
		text, err := t.projectTools.audio.Transcribe(ctx, grant.FishID, info.Binding, wav)
		if err != nil {
			return "", err
		}
		result, err := localProcessJSON(map[string]any{"text": text, "model": "sensevoice", "artifact_id": in.ArtifactID})
		return t.audioResult(ctx, proof, result, err)
	default:
		return "", errors.New("未知的 audio.cpp 工具")
	}
}

func nameToAudioCppCapability(name string) string {
	switch name {
	case localAudioCppSynthesizeTool:
		return "audio-cpp.synthesize"
	case localAudioCppTranscribeTool:
		return "audio-cpp.transcribe"
	default:
		return "audio-cpp.models"
	}
}

func (t *localToolSet) createAudioCppJob(ctx context.Context, host *localProjectToolHost, grant localWorkspaceGrant, installed pluginhost.InstalledPackage, source *companion.SourceRef, op companion.LocalToolCheckpoint, capability, binding string) (pluginhost.Job, bool, error) {
	cfg, err := host.store.Configuration(ctx, localAudioCppPackage)
	if err != nil {
		return pluginhost.Job{}, false, err
	}
	call := pluginhost.Invocation{Account: grant.FishID, Thread: grant.OwnerID, Requester: grant.OwnerID, Purpose: "audio.cpp local speech", RequestKey: op.Key, Authorization: op.Grant, SourceVersions: map[string]int{source.EventID: source.Revision}}
	if err := pluginhost.Authorize(installed.Package, pluginhost.Grant{Account: grant.FishID, Plugin: installed.Package.ID, Version: installed.Package.Version, Permissions: installed.Permissions}, call, localAudioCppGrants); err != nil {
		return pluginhost.Job{}, false, err
	}
	args, err := json.Marshal(localAudioCppJobInput{Binding: binding, Origin: source, Trace: t.traceID})
	if err != nil {
		return pluginhost.Job{}, false, err
	}
	job, created, err := host.store.CreateJob(ctx, pluginhost.Job{Plugin: localAudioCppPackage, Version: installed.Package.Version, PackageDigest: installed.Digest, ConfigRevision: strconv.Itoa(cfg.Revision), Context: call, Tool: capability, Arguments: args})
	if err != nil || !created {
		return job, false, err
	}
	job, err = host.store.ClaimJob(ctx, job.ID, job.Revision)
	return job, true, err
}

func (t *localToolSet) publishAudioCpp(ctx context.Context, grant localWorkspaceGrant, source *companion.SourceRef, job string, wav []byte) (localArtifact, error) {
	parent := stationProjectToolTasksDir(t.access.home.dataDir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return localArtifact{}, err
	}
	dir, err := os.MkdirTemp(parent, "audio-cpp-")
	if err != nil {
		return localArtifact{}, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "speech.wav")
	if err := os.WriteFile(path, wav, 0600); err != nil {
		return localArtifact{}, err
	}
	return t.access.home.artifacts.publishFile(ctx, localArtifactInput{Key: job, Expected: mediaspec.SpeechSHA256(wav), project: localAudioCppPackage}, source, t.access, grant, path, nil)
}

type localAudioCppJobInput struct {
	Binding string               `json:"binding"`
	Origin  *companion.SourceRef `json:"origin"`
	Trace   string               `json:"trace"`
}

func cancelAudioCppJob(ctx context.Context, host *localProjectToolHost, job pluginhost.Job) error {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := host.store.FinishJob(save, job.ID, job.Revision, "cancelled", nil)
	return errors.Join(errAudioAccess, err)
}

// A checkpoint is a read of the original receipt. Never submit text here.
func (t *localToolSet) audioCppCheckpointView(op companion.LocalToolCheckpoint, g localWorkspaceGrant) map[string]any {
	view := map[string]any{"tool": op.Tool, "state": "needs_review", "recovered": true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if t.projectTools == nil || t.projectTools.audio == nil || !t.audioAllowed(ctx, op.Tool, g) {
		return view
	}
	host, err := t.projectTools.forFish(g.FishID)
	if err != nil {
		return view
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localAudioCppPackage, capability: "audio-cpp.synthesize"})
	if err != nil {
		return view
	}
	cfg, err := host.store.Configuration(ctx, localAudioCppPackage)
	if err != nil {
		return view
	}
	job, err := host.store.JobByRequest(ctx, localAudioCppPackage, g.OwnerID, op.Key)
	var args localAudioCppJobInput
	if err != nil || job.Tool != "audio-cpp.synthesize" || job.Context.Account != g.FishID || job.Context.Thread != g.OwnerID ||
		job.Context.Requester != g.OwnerID || job.Context.Authorization != op.Grant || job.PackageDigest != installed.Digest ||
		job.ConfigRevision != strconv.Itoa(cfg.Revision) || json.Unmarshal(job.Arguments, &args) != nil || args.Binding == "" {
		return view
	}
	info, err := t.projectTools.audio.Info(ctx, g.FishID)
	if err != nil || info.Binding != args.Binding {
		return view
	}
	if args.Origin == nil && args.Trace == "" {
		// Older jobs recorded only the deployment. Accept a committed artifact as
		// proof of the source, never an incomplete record or the owner ID alone.
		if job.State != "completed" || len(job.Artifacts) != 1 {
			return view
		}
		a, err := t.access.home.artifacts.read(job.Artifacts[0])
		if err != nil || a.Request != job.ID || a.ProjectTool != localAudioCppPackage || a.Owner != g.OwnerID || a.Fish != g.FishID {
			return view
		}
		args.Origin = a.Source
	} else if t.checkProjectRequestMemory(ctx, args.Trace, args.Origin) != nil {
		return view
	}
	if args.Origin == nil || !g.ownsProjectSource(args.Origin) || job.Context.SourceVersions[args.Origin.EventID] != args.Origin.Revision ||
		!t.access.home.artifacts.sourceValid(localArtifact{Fish: g.FishID, Owner: g.OwnerID, Request: args.Trace, Source: args.Origin}) {
		return view
	}
	result := t.localProjectResult(ctx, op.Tool, job)
	result["recovered"] = true
	return result
}

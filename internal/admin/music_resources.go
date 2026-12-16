package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
)

var errMusicInputs = errors.New("音乐任务原件、声线登记或工具授权已变化")

// The task keeps a digest, never a second copy of the recording, host paths
// or registration data. Read the original again at each transfer boundary.
func (p *permittedTools) musicResourceDigest(ctx context.Context, spec *songSpec, requester string, verify bool) (string, error) {
	return p.musicResourceDigestIn(ctx, spec, requester, verify, nil)
}

func (p *permittedTools) musicResourceDigestIn(ctx context.Context, spec *songSpec, requester string, verify bool, catalog *songCatalog) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if spec == nil || (spec.Reference == "" && spec.VoiceID == "" && spec.VoiceProfile == "") {
		return "", nil
	}
	store, err := p.manager.packageStore()
	if err != nil {
		return "", errMusicInputs
	}
	installation, err := store.Installed(ctx, "music")
	if err != nil || installation.Removed || !installation.Enabled {
		return "", errMusicInputs
	}
	cfg, err := store.Configuration(ctx, "music")
	if err != nil {
		return "", errMusicInputs
	}
	fields := []any{"music-input-v1", p.trace.Account, p.trace.Thread, requester, installation.Digest, installation.Revision, cfg.Revision, spec.Reference, spec.ReferenceHash, spec.VoiceID, spec.VoiceProfile}
	if spec.Reference != "" {
		if strings.HasPrefix(spec.Reference, "speech-job-") {
			draft, err := p.musicDraftDigest(ctx, store, spec, requester, verify)
			if err != nil {
				return "", err
			}
			fields = append(fields, "draft", draft)
		} else {
			asset, _, err := p.musicReferenceIn(ctx, spec.Reference, verify, catalog)
			if err != nil || spec.ReferenceHash == "" || asset.Hash != spec.ReferenceHash {
				return "", errMusicInputs
			}
			fields = append(fields, "recording", asset.Scope, asset.Account, asset.Bytes, asset.MIME, librarySong(asset, p.trace.Account))
		}
	}
	if spec.VoiceID != "" || spec.VoiceProfile != "" {
		voices, err := p.accessibleVoices()
		if err != nil || spec.VoiceProfile == "" || strings.HasPrefix(spec.VoiceProfile, "private-") && !p.privileged() {
			return "", errMusicInputs
		}
		var match *voiceEntry
		for i := range voices {
			v := &voices[i]
			if v.ProfileID != spec.VoiceProfile || !voiceSupportsRVC(*v) {
				continue
			}
			if match != nil {
				return "", errMusicInputs
			}
			match = v
		}
		if match == nil || spec.VoiceID != "" && match.ID != spec.VoiceID || !match.Public && requester != p.trace.Sender {
			return "", errMusicInputs
		}
		if verify {
			var files []voiceFile
			for _, f := range match.Weights {
				if strings.EqualFold(f.Kind, "rvc") || strings.EqualFold(f.Kind, "index") || strings.EqualFold(f.Kind, "rvc_index") {
					files = append(files, f)
				}
			}
			if len(files) > 0 && p.verifyNamedSpeechFiles(ctx, *match, files) != nil {
				return "", errMusicInputs
			}
		}
		fields = append(fields, voiceEntryDigest(*match))
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return "", errMusicInputs
	}
	return namedSpeechSHA(raw), nil
}

// A speech draft never joins the shared song library. Its host job must still
// be completed under the same installation, requester and named voice.
func (p *permittedTools) musicDraftDigest(ctx context.Context, store *pluginhost.Store, spec *songSpec, requester string, verify bool) (string, error) {
	id := strings.TrimPrefix(spec.Reference, "speech-job-")
	j, err := store.Job(ctx, id)
	if err != nil || j.ID != id || j.Plugin != "speech" || j.State != "completed" || j.CancelRequested || spec.Engine != "rvc" ||
		j.Context.Account != p.trace.Account || j.Context.Thread != p.trace.Thread || j.Context.Requester != requester ||
		requester != p.trace.Sender || len(spec.ReferenceHash) != 64 {
		return "", errMusicInputs
	}
	i, err := store.Installed(ctx, "speech")
	if err != nil || i.Removed || !i.Enabled || j.PackageDigest != i.Digest || j.Version != i.Package.Version {
		return "", errMusicInputs
	}
	cfg, err := store.Configuration(ctx, "speech")
	if err != nil || j.ConfigRevision != strconv.Itoa(cfg.Revision) {
		return "", errMusicInputs
	}
	epoch, err := p.manager.memory.RecallEpoch(ctx)
	if err != nil || epoch != j.Context.EvidenceEpoch {
		return "", errMusicInputs
	}
	for event := range j.Context.SourceVersions {
		if _, err := p.manager.memory.ReadEvent(ctx, []string{companion.ScopeID("wechat", p.trace.Account, p.trace.Thread)}, event); err != nil {
			return "", errMusicInputs
		}
	}
	var source, manifest string
	switch j.Tool {
	case "speech.synthesize_named":
		var input struct{ Voice struct{ ID, Version string } }
		if json.Unmarshal(j.Arguments, &input) != nil || input.Voice.ID == "" || input.Voice.Version == "" || !p.workspaceExecutionAllowed() || p.manager.agent.config().Host.Mode != "full" {
			return "", errMusicInputs
		}
		voices, err := p.accessibleVoices()
		if err != nil {
			return "", errMusicInputs
		}
		for _, v := range voices {
			if v.ID == input.Voice.ID {
				if source != "" || !v.Public && (!p.privileged() || !p.manager.agent.config().CrossConversation) {
					return "", errMusicInputs
				}
				source = voiceEntryDigest(v)
			}
		}
		if source == "" {
			return "", errMusicInputs
		}
		var ok bool
		manifest, ok, err = namedSpeechManifestResourceProof(ctx, p.executionContext().Public)
		if err != nil || !ok {
			return "", errMusicInputs
		}
		if verify {
			// The scheduler now has a different task ID. Prove current access
			// and the original private checkpoint without replaying synthesis.
			raw, err := store.PrivateJobResult(ctx, j, func(ctx context.Context, current pluginhost.Job) error {
				if p.speechPluginAuthorization() == "" || !p.workspaceExecutionAllowed() || p.manager.agent.config().Host.Mode != "full" ||
					current.Context.Requester != p.trace.Sender || current.Context.Thread != p.trace.Thread {
					return errMusicInputs
				}
				return ctx.Err()
			})
			var checkpoint namedSpeechCheckpoint
			if err != nil || strictServicePluginJSON(raw, &checkpoint) != nil || checkpoint.JobID != j.ID ||
				checkpoint.Result.Audio.SHA256 != spec.ReferenceHash || checkpoint.Result.Voice.ID != input.Voice.ID ||
				checkpoint.Result.Voice.Version != input.Voice.Version {
				return "", errMusicInputs
			}
			// Legacy checkpoints can use defaults only when the entire resolved
			// set still matches the version recorded at synthesis.
			resource, err := p.namedSpeechResource(ctx, input.Voice.ID, checkpoint.FileIDs)
			if err != nil || resource.Version != input.Voice.Version || voiceEntryDigest(resource.Voice) != source {
				return "", errMusicInputs
			}
			grants, _ := json.Marshal(i.Permissions)
			policy := namedSpeechPluginPolicy{invocation: j.Context, arguments: j.Arguments, resource: resource,
				manifestProof: manifest, packageDigest: i.Digest, configRevision: cfg.Revision, grantProof: string(grants)}
			if checkpoint.Binding != policy.binding() {
				return "", errMusicInputs
			}
		}
	case "speech.synthesize":
	default:
		return "", errMusicInputs
	}
	raw, _ := json.Marshal([]any{j.ID, j.Revision, j.Context, namedSpeechSHA(j.Arguments), j.PackageDigest, j.ConfigRevision, i.Revision, source, manifest})
	return namedSpeechSHA(raw), nil
}

func (p *permittedTools) checkMusicResources(ctx context.Context, task agentTask, verify bool) error {
	digest, err := p.musicResourceDigest(ctx, task.MusicSpec, task.Sender, verify)
	if err != nil || digest != task.MusicResources {
		return errMusicInputs
	}
	return nil
}

func (p *permittedTools) guardMusicSubmission(ctx context.Context, spec *songSpec, kind string) (context.Context, string, error) {
	stamp, err := p.musicResourceDigest(ctx, spec, p.trace.Sender, false)
	if err != nil {
		return ctx, "", err
	}
	authority := p.localMusicAuthorization()
	if authority == "" || !p.musicKindPermitted(kind) {
		return ctx, "", errMusicInputs
	}
	guarded := withOutputAuthority(ctx, func(current context.Context) error {
		if err := checkOutputAuthority(ctx); err != nil {
			return err
		}
		if p.localMusicAuthorization() != authority || !p.musicKindPermitted(kind) {
			return errMusicInputs
		}
		return p.checkMusicResources(current, agentTask{Sender: p.trace.Sender, MusicSpec: spec, MusicResources: stamp}, false)
	})
	return guarded, stamp, nil
}

// Claim the original operation only after service startup, reference
// preparation and authorization checks have all succeeded.
func (p *permittedTools) submitBoundMusic(ctx context.Context, name, path string, args json.RawMessage, body any, spec *songSpec, resources string) (map[string]any, error) {
	if err := checkOutputAuthority(ctx); err != nil {
		return nil, err
	}
	task := agentTask{Sender: p.trace.Sender, MusicSpec: spec, MusicResources: resources}
	if err := p.checkMusicResources(ctx, task, true); err != nil {
		return nil, err
	}
	result, err := p.claimBoundCall(ctx, name, args, nil, resources, func() (any, error) {
		data, _, err := p.yueRequest(ctx, "POST", path, body, p.operationID(name, args))
		if err != nil {
			return nil, err
		}
		var reply map[string]any
		if err := json.Unmarshal(data, &reply); err != nil {
			return nil, err
		}
		if id, ok := reply["id"].(string); ok {
			reply["job_id"] = id
		}
		return reply, nil
	})
	if err != nil {
		return nil, err
	}
	var job map[string]any
	if json.Unmarshal([]byte(result), &job) != nil {
		return nil, toolInputError("歌曲任务响应无效")
	}
	return job, nil
}

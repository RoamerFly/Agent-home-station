package station

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/websession"
)

const nativeRVCRoute = "/api/local/project-tools/rvc/native"

var rvcWorkshop = workshop{"rvc", "rvc", ">=0.1.3 <0.2.0", "RVC 换声与分离"}

const nativeVoiceRoute = "/api/local/project-tools/station-speech/native"

var voiceWorkshop = workshop{"station-speech", "registered-voice", ">=0.1.3 <0.2.0", "登记声线合成"}

func (k workshop) nativeAudioCLI() bool { return k.speech() || k == voiceWorkshop || k == rvcWorkshop }

func (s *localProjectTools) audioResourceRoot(caller string) string {
	if caller == "wechat" {
		return filepath.Join(s.home.root, "WeChat Projects")
	}
	return filepath.Join(s.home.root, "home")
}
func (s *localProjectTools) audioResourceRoutes(owner *websession.Store, mux *http.ServeMux) {
	for route, kind := range map[string]workshop{nativeRVCRoute: rvcWorkshop, nativeVoiceRoute: voiceWorkshop} {
		s.workshopApprovalRoute(kind, route, owner, mux)
		mux.HandleFunc("POST "+route+"/inspect", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Source string `json:"source"`
			}
			if !websession.Decode(w, r, &q) {
				return
			}
			dir := s.options.CatalogDirectory
			catalog, e := pluginhost.DiscoverTools(dir)
			if e != nil {
				websession.Fail(w, 409, "请核对"+kind.label+"独立工具目录")
				return
			}
			var review any
			if kind == rvcWorkshop {
				tool, _ := rvcbridge.Discover(dir, catalog)
				review, e = rvcbridge.Inspect(r.Context(), tool, q.Source)
			} else {
				tool, _ := voicebridge.Discover(dir, catalog)
				review, e = voicebridge.Inspect(r.Context(), tool, q.Source)
			}
			if e != nil {
				websession.Fail(w, 409, e.Error())
				return
			}
			websession.Respond(w, 200, review)
		}))
	}
}

const nativeASRRoute = "/api/local/project-tools/audio-cpp/native"

const nativeTTSRoute = nativeASRRoute + "/synthesize"

var ttsWorkshop = workshop{"audio-cpp", "synthesize", ">=0.1.3 <0.2.0", "本机语音合成"}

func (k workshop) speech() bool { return k == asrWorkshop || k == ttsWorkshop }
func (a workshopApproval) speechApproval(k workshop) asrbridge.Approval {
	if k == ttsWorkshop {
		return a.TTS
	}
	return a.ASR
}

var asrWorkshop = workshop{"audio-cpp", "transcribe", ">=0.1.3 <0.2.0", "本机语音转写"}

func (s *localProjectTools) inspectSpeech(ctx context.Context, kind workshop, source string) (asrbridge.Approval, error) {
	dir := s.options.CatalogDirectory
	catalog, e := pluginhost.DiscoverTools(dir)
	if e != nil {
		return asrbridge.Approval{}, asrbridge.ErrAccess
	}
	tool, _ := asrbridge.Discover(dir, catalog)
	if kind == ttsWorkshop {
		return asrbridge.InspectSpeech(ctx, tool, source)
	}
	return asrbridge.Inspect(ctx, tool, source)
}

func (s *localProjectTools) asrReviewRoute(owner *websession.Store, mux *http.ServeMux) {
	for route, kind := range map[string]workshop{nativeASRRoute: asrWorkshop, nativeTTSRoute: ttsWorkshop} {
		mux.HandleFunc("POST "+route+"/inspect", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Source string `json:"source"`
			}
			if !websession.Decode(w, r, &q) {
				return
			}
			checked, e := s.inspectSpeech(r.Context(), kind, q.Source)
			if e != nil {
				websession.Fail(w, 409, e.Error())
				return
			}
			websession.Respond(w, 200, checked)
		}))
	}
}

// The project must never be able to write to its own engine or model.
func (s *localProjectTools) separateSpeech(a asrbridge.Approval, caller string) bool {
	if caller == "wechat" {
		return a.Allowed(filepath.Join(s.home.root, "WeChat Projects"))
	}
	access, _ := s.projectOwner()
	if access == nil {
		return false
	}
	if caller != "station" {
		access.appID = caller
	}
	grant, e := access.resolve()
	return e == nil && a.Allowed(filepath.Join(grant.Directory, "projects"))
}

func (s *localProjectTools) nativeAudioPackage(kind workshop, a workshopApproval, project string, sent time.Time) (portablebridge.Package, error) {
	since, e := time.Parse(time.RFC3339Nano, a.Since)
	if e != nil || !sent.After(since) || project == "" || a.Project != project || a.Manifest == "" {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	dir := s.options.CatalogDirectory
	catalog, e := pluginhost.DiscoverTools(dir)
	if e != nil {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	if kind == rvcWorkshop {
		tool, pkg := rvcbridge.Discover(dir, catalog)
		if tool.Descriptor != a.Manifest || tool != a.RVC.Tool || !a.RVC.Allowed(s.audioResourceRoot(a.Caller)) {
			return portablebridge.Package{}, rvcbridge.ErrAccess
		}
		return pkg, nil
	}
	if kind == voiceWorkshop {
		tool, pkg := voicebridge.Discover(dir, catalog)
		if tool.Descriptor != a.Manifest || tool != a.Voice.Tool || !a.Voice.Allowed(s.audioResourceRoot(a.Caller)) {
			return portablebridge.Package{}, voicebridge.ErrAccess
		}
		return pkg, nil
	}
	tool, pkg := asrbridge.Discover(dir, catalog)
	if tool != a.speechApproval(kind).Tool || tool.Descriptor != a.Manifest || !s.separateSpeech(a.speechApproval(kind), a.Caller) {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	return pkg, nil
}

func (t *localToolSet) nativeAudioPackage(kind workshop) (portablebridge.Package, error) {
	n := t.native
	if n == nil {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	original := n.asr
	if kind == ttsWorkshop || kind == voiceWorkshop || kind == rvcWorkshop {
		if !t.nativeWritable() || !slices.Contains(n.approval.Writes[n.caller], "server_write") {
			return portablebridge.Package{}, asrbridge.ErrAccess
		}
		original = n.tts
		if kind == voiceWorkshop {
			original = n.voice
		} else if kind == rvcWorkshop {
			original = n.rvc
		}
	}
	if original.Manifest == "" || t.inspectOnly || t.publicUseOnly || !n.live() || n.caller != projectCaller(t.creatorApp) || t.projectPaused() {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	a, e := t.projectTools.readWorkshopApproval(kind, n.caller)
	if e != nil || a != original {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	return t.projectTools.nativeAudioPackage(kind, a, n.approval.Revision, t.requestTime)
}
func (t *localToolSet) callWorkspaceNativeAudio(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	access, _, e := t.nativeAccess(ctx)
	if e != nil {
		return "", e
	}
	kind := asrWorkshop
	if name == nativeRVCName {
		kind = rvcWorkshop
	}
	if name == nativeVoiceName {
		kind = voiceWorkshop
	}
	if name == nativeSpeechName {
		kind = ttsWorkshop
	}
	pkg, e := t.nativeAudioPackage(kind)
	if e != nil {
		return "", e
	}
	release := t.projectTools.markActive(kind.id)
	defer release()
	n := t.native
	n.used = true
	if kind == rvcWorkshop {
		n.rvcUsed = true
	} else if kind == voiceWorkshop {
		n.voiceUsed = true
	} else if kind == ttsWorkshop {
		n.ttsUsed = true
	} else {
		n.asrUsed = true
	}
	watch := func(c context.Context) error {
		if _, e := t.nativeAudioPackage(kind); e != nil {
			return e
		}
		_, _, e := t.nativeAccess(c)
		return e
	}
	in := portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Validate: t.ValidateGenerationSources, Watch: watch}
	if kind == rvcWorkshop {
		if t.traceID == "" {
			return "", errDirectoryDenied
		}
		return rvcbridge.Invoke(ctx, n.rvc.RVC, t.projectTools.audioResourceRoot(n.caller), pkg, in, raw, t.productWriter(ctx, kind, n.rvc))
	}
	if kind == voiceWorkshop {
		if t.traceID == "" {
			return "", errDirectoryDenied
		}
		return voicebridge.Synthesize(ctx, n.voice.Voice, t.projectTools.audioResourceRoot(n.caller), pkg, in, raw, t.productWriter(ctx, kind, n.voice))
	}
	if kind == ttsWorkshop {
		if t.traceID == "" {
			return "", errDirectoryDenied
		}
		return asrbridge.Synthesize(ctx, n.tts.TTS, pkg, in, raw, t.productWriter(ctx, kind, n.tts))
	}
	return asrbridge.Invoke(ctx, n.asr.ASR, pkg, in, raw)
}

package station

import (
	"context"
	"crypto/rand"

	"encoding/json"
	"errors"

	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const documentPackage = "document-workshop"
const nativeDocumentRoute = "/api/local/project-tools/document-workshop/native"

const nativeDocumentOutputRoute = "/api/local/project-tools/document-workshop/output"
const audioPackage = "audio-workshop"
const nativeAudioRoute = "/api/local/project-tools/audio-workshop/native"

type workshop struct{ id, stem, versions, label string }

var documentWorkshop = workshop{documentPackage, "document", ">=0.1.16 <0.2.0", "文档工坊"}
var documentOutputWorkshop = workshop{documentPackage, "document-output", documentWorkshop.versions, "文档工坊另存"}
var audioWorkshop = workshop{audioPackage, "audio", ">=0.1.4 <0.2.0", "音频工坊"}

// Workshop permission is narrower than project access and has its own
// revision. Changing it must not retire in-flight project write tasks.
type workshopApproval struct {
	RVC      rvcbridge.Approval   `json:"rvc,omitzero"`
	Voice    voicebridge.Approval `json:"voice,omitzero"`
	Media    mediabridge.Approval `json:"media,omitzero"`
	TTS      asrbridge.Approval   `json:"tts,omitzero"`
	ASR      asrbridge.Approval   `json:"asr,omitzero"`
	Since    string               `json:"since,omitempty"`
	Caller   string               `json:"caller,omitempty"`
	Python   string               `json:"python_sha256"`
	Revision string               `json:"revision"`
	Project  string               `json:"project"`
	Manifest string               `json:"manifest"`
}

// Keep the original station fields at the top level for older owner UIs.
type workshopReview struct {
	workshopScope
	Python   string          `json:"python_sha256,omitempty"`
	Manifest string          `json:"manifest,omitempty"`
	Apps     []workshopScope `json:"apps"`
}

type workshopScope struct {
	RVC         rvcbridge.Selection   `json:"rvc,omitempty"`
	VoiceIDs    string                `json:"voice_ids,omitempty"`
	Media       *mediabridge.Approval `json:"media,omitempty"`
	Resources   string                `json:"resources,omitempty"`
	Caller      string                `json:"caller"`
	Revision    string                `json:"revision"`
	Review      string                `json:"review,omitempty"`
	Approved    string                `json:"approved,omitempty"`
	Active      bool                  `json:"active"`
	Unavailable bool                  `json:"unavailable,omitempty"`
}

func (s *localProjectTools) workshopApprovalPath(kind workshop, caller string) string {
	var name string
	switch caller {
	case "station":
		name = "native-" + kind.stem + ".json"
	case "bilibili", "douyin", "wechat":
		name = "native-" + kind.stem + "-" + caller + ".json"
	default:
		return ""
	}
	return filepath.Join(stationAuthorityDir(s.home.dataDir), name)
}

func (s *localProjectTools) readWorkshopApproval(kind workshop, caller string) (workshopApproval, error) {
	var a workshopApproval
	path := s.workshopApprovalPath(kind, caller)
	if path == "" {
		return a, errDirectoryDenied
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil || tooltask.Decode(b, &a) != nil || len(a.Revision) != 64 {
		return workshopApproval{}, errDirectoryDenied
	}
	// A record saved before per-app approval belongs only to main chat.
	if a.Caller == "" && kind == documentWorkshop {
		a.Caller = "station"
	}
	if a.Caller != caller {
		return workshopApproval{}, errDirectoryDenied
	}
	return a, nil
}

func validWorkshop(kind workshop, p discoveredToolPackage) bool {
	if kind.reader() && p.Files["runtime/ReadPublic.exe"] == "" {
		return false
	}
	return p.ID == kind.id && p.standalone && p.Status == "ready" && p.Files["Tool.exe"] != "" && (kind.nativeAudioCLI() || p.Files["runtime/standalone.py"] != "") && pluginhost.DependencyCompatible(kind.versions, p.Version)
}

func (s *localProjectTools) workshopProjects(ctx context.Context, kind workshop) map[string]string {
	// Public readers bind the live owner and package, with no project rights.
	if kind.reader() {
		keys := map[string]string{}
		if key := s.readerOwnerKey(kind); key != "" {
			for _, caller := range []string{"station", "bilibili", "douyin", "wechat"} {
				keys[caller] = key
			}
		}
		return keys
	}
	a, err := s.readProjectApproval()
	if err != nil || len(a.Targets) == 0 {
		return nil
	}
	_, key := s.projectOwner()
	current, _ := s.currentProjectBuild()
	if key == "" || a.Owner != key || current == nil || *current != a.Build {
		return nil
	}
	projects := map[string]string{}
	for caller, version := range a.Targets {
		if kind != documentWorkshop && kind != asrWorkshop && kind != mediaWorkshop && (!slices.Contains(a.Writes[caller], "server_write") || !current.permits("server_write")) {
			continue
		}
		// WeChat resolves its project only when the original inbound event is known.
		if caller == "wechat" {
			if version != "" && version == a.WechatSince && pluginhost.DependencyCompatible(">=0.1.21 <0.2.0", current.Version) {
				projects[caller] = a.Revision
			}
			continue
		}
		if s.workshopApprovalPath(kind, caller) != "" && version != "" && projectProbe(ctx, s.projectAccess(a, caller), version) == version {
			projects[caller] = a.Revision
		}
	}
	return projects
}

func workshopReviewKey(kind workshop, caller, project, revision, manifest, python string) string {
	return localCheckpointKey(kind.stem+"-read", caller, project, revision, manifest, python)
}

func (s *localProjectTools) reviewWorkshop(ctx context.Context, kind workshop, v *localProjectToolView, p discoveredToolPackage) {
	r := &workshopReview{}
	show := false
	var projects map[string]string
	if v.CatalogState != "duplicate" && validWorkshop(kind, p) && v.Native != nil && v.Native.Verified && v.Native.DependenciesReady {
		if !kind.nativeAudioCLI() {
			r.Python, _ = documentbridge.Runtime(p.directory)
		}
		if r.Python != "" || kind.nativeAudioCLI() {
			r.Manifest = p.digest
			projects = s.workshopProjects(ctx, kind)
			show = true
		}
	}
	for _, caller := range []string{"station", "bilibili", "douyin", "wechat"} {
		a, err := s.readWorkshopApproval(kind, caller)
		scope := workshopScope{Caller: caller, Revision: a.Revision, Approved: a.Manifest, Unavailable: err != nil}
		if kind == rvcWorkshop {
			scope.RVC = a.RVC.Selected
			scope.Resources = a.RVC.Source
		} else if kind == voiceWorkshop {
			scope.Resources = a.Voice.Source
			scope.VoiceIDs = a.Voice.IDs
		} else if kind.speech() {
			scope.Resources = a.speechApproval(kind).Source
		} else if kind == mediaWorkshop && a.Manifest != "" {
			scope.Media = &a.Media
			scope.Resources = a.Media.Source
		}
		if a.Manifest != "" || err != nil {
			show = true
		}
		if project := projects[caller]; project != "" && err == nil {
			scope.Review = workshopReviewKey(kind, caller, project, a.Revision, p.digest, r.Python)
			scope.Active = a.Project == project && a.Manifest == p.digest && a.Python == r.Python
			if kind == rvcWorkshop && scope.Active {
				tool := a.RVC.Tool
				scope.Active = tool.Directory == p.directory && tool.Descriptor == p.digest && a.RVC.Confirm(tool, s.audioResourceRoot(caller), true, false) == nil
			}
			if kind == voiceWorkshop && scope.Active {
				tool := a.Voice.Tool
				scope.Active = tool.Directory == p.directory && tool.Descriptor == p.digest && a.Voice.Confirm(tool, s.audioResourceRoot(caller), true) == nil
			}
			if kind.speech() && scope.Active {
				tool := a.speechApproval(kind).Tool
				scope.Active = tool.Directory == p.directory && tool.Descriptor == p.digest
			}
			if kind == mediaWorkshop && scope.Active {
				_, e := s.mediaPackage(a, project, time.Now())
				scope.Active = e == nil
			}
			if scope.Active {
				v.Native.StationAuthorized = true
				if !v.Installed {
					v.BusinessState = "native_read_only"
					if kind != documentWorkshop && kind != asrWorkshop && kind != mediaWorkshop && !kind.reader() {
						v.BusinessState = "native_file_access"
					}
				}
			}
		}
		if caller == "station" {
			r.workshopScope = scope
		} else {
			r.Apps = append(r.Apps, scope)
		}
	}
	if show {
		switch kind {
		case documentWorkshop:
			v.NativeDocument = r
		case documentOutputWorkshop:
			v.NativeDocumentOutput = r
		case audioWorkshop:
			v.NativeAudio = r
		case rvcWorkshop:
			v.NativeRVC = r
		case voiceWorkshop:
			v.NativeVoice = r
		case mediaWorkshop:
			v.NativeMedia = r
		case asrWorkshop:
			v.NativeASR = r
		case ttsWorkshop:
			v.NativeTTS = r
		default:
			if kind.reader() {
				v.NativeReader = r
			}
		}
	}
}

type workshopDecision struct {
	RVC      rvcbridge.Approval   `json:"rvc,omitzero"`
	Voice    voicebridge.Approval `json:"voice,omitzero"`
	Media    mediabridge.Approval `json:"media,omitzero"`
	TTS      asrbridge.Approval   `json:"tts,omitzero"`
	ASR      asrbridge.Approval   `json:"asr,omitzero"`
	Caller   string               `json:"caller,omitempty"`
	Revision string               `json:"revision"`
	Action   string               `json:"action"`
	Review   string               `json:"review,omitempty"`
}

func (s *localProjectTools) decideWorkshop(ctx context.Context, kind workshop, d workshopDecision, active func() bool) error {
	if d.Caller == "" {
		d.Caller = "station"
	}
	path := s.workshopApprovalPath(kind, d.Caller)
	if path == "" {
		return errDirectoryDenied
	}
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	unlock, err := hostfile.Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	a, err := s.readWorkshopApproval(kind, d.Caller)
	if err != nil || d.Revision != a.Revision || !active() {
		return errDirectoryDenied
	}
	next := workshopApproval{Caller: d.Caller, Revision: localCheckpointKey(rand.Text())}
	switch d.Action {
	case "approve":
		scan := scanToolDirectory(s.options.CatalogDirectory)
		p := scan.packages[kind.id]
		if scan.conflicts[kind.id] || !validWorkshop(kind, p) {
			return errDirectoryDenied
		}
		v := nativePreview(p, "plugin.json")
		project := s.workshopProjects(ctx, kind)[d.Caller]
		if kind == voiceWorkshop || kind == rvcWorkshop {
			dir := s.options.CatalogDirectory
			catalog, e := pluginhost.DiscoverTools(dir)
			if e != nil {
				return errDirectoryDenied
			}
			if kind == rvcWorkshop {
				tool, _ := rvcbridge.Discover(dir, catalog)
				if tool.Descriptor != p.digest || d.RVC.Tool != tool || d.RVC.Confirm(tool, s.audioResourceRoot("station"), true, true) != nil || d.RVC.Confirm(tool, s.audioResourceRoot("wechat"), true, false) != nil {
					return errDirectoryDenied
				}
				next.RVC = d.RVC
			} else {
				tool, _ := voicebridge.Discover(dir, catalog)
				if tool.Descriptor != p.digest || d.Voice.Tool != tool || d.Voice.Confirm(tool, s.audioResourceRoot("station"), true) != nil || d.Voice.Confirm(tool, s.audioResourceRoot("wechat"), true) != nil {
					return errDirectoryDenied
				}
				next.Voice = d.Voice
			}
		} else if kind.speech() {
			chosen := d.ASR
			if kind == ttsWorkshop {
				chosen = d.TTS
			}
			checked, e := s.inspectSpeech(ctx, kind, chosen.Source)
			if e != nil || checked != chosen || checked.Tool.Descriptor != p.digest || !s.separateSpeech(checked, d.Caller) {
				return errDirectoryDenied
			}
			if kind == ttsWorkshop {
				next.TTS = checked
			} else {
				next.ASR = checked
			}
		} else {
			next.Python, _ = documentbridge.Runtime(p.directory)
			if kind == mediaWorkshop {
				tool, _ := s.discoverMedia()
				if !s.mediaSourceAllowed(d.Media.Source) || tool.Descriptor != p.digest || tool.Python != next.Python || d.Media.Confirm(tool, filepath.Join(s.home.root, "home"), true) != nil {
					return errDirectoryDenied
				}
				next.Media = d.Media
			}
		}
		if v == nil || !v.Verified || !v.DependenciesReady || project == "" || (!kind.nativeAudioCLI() && next.Python == "") || d.Review != workshopReviewKey(kind, d.Caller, project, a.Revision, p.digest, next.Python) {
			return errDirectoryDenied
		}
		next.Project, next.Manifest = project, p.digest
		if d.Caller == "wechat" || kind == mediaWorkshop || kind.reader() || kind.nativeAudioCLI() {
			next.Since = time.Now().UTC().Format(time.RFC3339Nano)
		}
	case "disable":
		if a.Manifest == "" || d.Review != "" {
			return errDirectoryDenied
		}
	default:
		return errDirectoryDenied
	}
	raw, err := json.Marshal(next)
	if err != nil || ctx.Err() != nil || !active() {
		return errDirectoryDenied
	}
	return hostfile.WritePrivate(path, raw)
}

func (s *localProjectTools) workshopApprovalRoute(kind workshop, route string, owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("PUT "+route, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d workshopDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		active := func() bool { _, _, ok := owner.Lookup(r); return ok && r.Context().Err() == nil }
		if s.decideWorkshop(r.Context(), kind, d, active) != nil {
			message := "未保存。请刷新并核对" + kind.label + "版本及当前入口的项目授权。"
			if kind.reader() {
				message = "请刷新并核对当前主人、" + kind.label + "版本和联网授权。"
			}
			websession.Fail(w, 409, message)
			return
		}
		websession.Respond(w, 200, map[string]bool{"saved": true})
	}))
}

func (t *localToolSet) workshopPackage(kind workshop, verify bool) (discoveredToolPackage, error) {
	var empty discoveredToolPackage
	n := t.native
	if n == nil {
		return empty, errDirectoryDenied
	}
	approved := n.document
	if kind != documentWorkshop {
		if !t.nativeWritable() || !slices.Contains(n.approval.Writes[n.caller], "server_write") {
			return empty, errDirectoryDenied
		}
		if kind == documentOutputWorkshop {
			approved = n.output
		} else {
			approved = n.audio
		}
	}
	if n.caller != projectCaller(t.creatorApp) || approved.Caller != n.caller || t.inspectOnly || t.publicUseOnly || approved.Project == "" || approved.Project != n.approval.Revision || !n.live() || t.projectPaused() {
		return empty, errDirectoryDenied
	}
	a, err := t.projectTools.readWorkshopApproval(kind, n.caller)
	if err != nil || a != approved {
		return empty, errDirectoryDenied
	}
	scan := scanToolDirectory(t.projectTools.options.CatalogDirectory)
	p := scan.packages[kind.id]
	if scan.conflicts[kind.id] || !validWorkshop(kind, p) || p.digest != a.Manifest {
		return empty, errDirectoryDenied
	}
	if py, _ := documentbridge.Runtime(p.directory); py == "" || py != a.Python {
		return empty, errDirectoryDenied
	}
	if verify {
		v := nativePreview(p, "plugin.json")
		if v == nil || !v.Verified || !v.DependenciesReady {
			return empty, errDirectoryDenied
		}
	}
	return p, nil
}

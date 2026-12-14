package station

import (
	"context"
	"crypto/rand"

	"encoding/json"
	"errors"

	"net/http"
	"os"
	"path/filepath"
	"time"

	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const documentPackage = "document-workshop"
const nativeDocumentRoute = "/api/local/project-tools/document-workshop/native"

// Document permission is narrower than project access and has its own
// revision. Changing it must not retire in-flight project write tasks.
type documentApproval struct {
	Since    string `json:"since,omitempty"`
	Caller   string `json:"caller,omitempty"`
	Python   string `json:"python_sha256"`
	Revision string `json:"revision"`
	Project  string `json:"project"`
	Manifest string `json:"manifest"`
}

// Keep the original station fields at the top level for older owner UIs.
type documentReview struct {
	documentScope
	Python   string          `json:"python_sha256,omitempty"`
	Manifest string          `json:"manifest,omitempty"`
	Apps     []documentScope `json:"apps"`
}

type documentScope struct {
	Caller      string `json:"caller"`
	Revision    string `json:"revision"`
	Review      string `json:"review,omitempty"`
	Approved    string `json:"approved,omitempty"`
	Active      bool   `json:"active"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

func (s *localProjectTools) documentApprovalPath(caller string) string {
	var name string
	switch caller {
	case "station":
		name = "native-document.json"
	case "bilibili", "douyin", "wechat":
		name = "native-document-" + caller + ".json"
	default:
		return ""
	}
	return filepath.Join(stationAuthorityDir(s.home.dataDir), name)
}

func (s *localProjectTools) readDocumentApproval(caller string) (documentApproval, error) {
	var a documentApproval
	path := s.documentApprovalPath(caller)
	if path == "" {
		return a, errDirectoryDenied
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil || tooltask.Decode(b, &a) != nil || len(a.Revision) != 64 {
		return documentApproval{}, errDirectoryDenied
	}
	// A record saved before per-app approval belongs only to main chat.
	if a.Caller == "" {
		a.Caller = "station"
	}
	if a.Caller != caller {
		return documentApproval{}, errDirectoryDenied
	}
	return a, nil
}

func validDocument(p discoveredToolPackage) bool {
	return p.ID == documentPackage && p.standalone && p.Status == "ready" && p.Files["Tool.exe"] != "" && p.Files["runtime/standalone.py"] != "" && pluginhost.DependencyCompatible(">=0.1.16 <0.2.0", p.Version)
}

func (s *localProjectTools) documentProjects(ctx context.Context) map[string]string {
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
		// WeChat resolves its project only when the original inbound event is known.
		if caller == "wechat" {
			if version != "" && version == a.WechatSince && pluginhost.DependencyCompatible(">=0.1.21 <0.2.0", current.Version) {
				projects[caller] = a.Revision
			}
			continue
		}
		if s.documentApprovalPath(caller) != "" && version != "" && projectProbe(ctx, s.projectAccess(a, caller), version) == version {
			projects[caller] = a.Revision
		}
	}
	return projects
}

func documentReviewKey(caller, project, revision, manifest, python string) string {
	return localCheckpointKey("document-read", caller, project, revision, manifest, python)
}

func (s *localProjectTools) reviewDocument(ctx context.Context, v *localProjectToolView, p discoveredToolPackage) {
	r := &documentReview{}
	var projects map[string]string
	if v.CatalogState != "duplicate" && validDocument(p) && v.Native != nil && v.Native.Verified && v.Native.DependenciesReady {
		r.Python, _ = documentbridge.Runtime(p.directory)
		if r.Python != "" {
			r.Manifest = p.digest
			projects = s.documentProjects(ctx)
			v.NativeDocument = r
		}
	}
	for _, caller := range []string{"station", "bilibili", "douyin", "wechat"} {
		a, err := s.readDocumentApproval(caller)
		scope := documentScope{Caller: caller, Revision: a.Revision, Approved: a.Manifest, Unavailable: err != nil}
		if a.Manifest != "" || err != nil {
			v.NativeDocument = r
		}
		if project := projects[caller]; project != "" && err == nil {
			scope.Review = documentReviewKey(caller, project, a.Revision, p.digest, r.Python)
			scope.Active = a.Project == project && a.Manifest == p.digest && a.Python == r.Python
			if scope.Active {
				v.Native.StationAuthorized = true
				if !v.Installed {
					v.BusinessState = "native_read_only"
				}
			}
		}
		if caller == "station" {
			r.documentScope = scope
		} else {
			r.Apps = append(r.Apps, scope)
		}
	}
}

type documentDecision struct {
	Caller   string `json:"caller,omitempty"`
	Revision string `json:"revision"`
	Action   string `json:"action"`
	Review   string `json:"review,omitempty"`
}

func (s *localProjectTools) decideDocument(ctx context.Context, d documentDecision, active func() bool) error {
	if d.Caller == "" {
		d.Caller = "station"
	}
	path := s.documentApprovalPath(d.Caller)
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
	a, err := s.readDocumentApproval(d.Caller)
	if err != nil || d.Revision != a.Revision || !active() {
		return errDirectoryDenied
	}
	next := documentApproval{Caller: d.Caller, Revision: localCheckpointKey(rand.Text())}
	switch d.Action {
	case "approve":
		scan := scanToolDirectory(s.options.CatalogDirectory)
		p := scan.packages[documentPackage]
		if scan.conflicts[documentPackage] || !validDocument(p) {
			return errDirectoryDenied
		}
		v := nativePreview(p, "plugin.json")
		project := s.documentProjects(ctx)[d.Caller]
		next.Python, _ = documentbridge.Runtime(p.directory)
		if v == nil || !v.Verified || !v.DependenciesReady || project == "" || next.Python == "" || d.Review != documentReviewKey(d.Caller, project, a.Revision, p.digest, next.Python) {
			return errDirectoryDenied
		}
		next.Project, next.Manifest = project, p.digest
		if d.Caller == "wechat" {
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

func (s *localProjectTools) documentApprovalRoute(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("PUT "+nativeDocumentRoute, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d documentDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		active := func() bool { _, _, ok := owner.Lookup(r); return ok && r.Context().Err() == nil }
		if s.decideDocument(r.Context(), d, active) != nil {
			websession.Fail(w, 409, "未保存。请刷新并核对文档工坊版本及当前入口的项目授权。")
			return
		}
		websession.Respond(w, 200, map[string]bool{"saved": true})
	}))
}

func (t *localToolSet) documentPackage(verify bool) (discoveredToolPackage, error) {
	var empty discoveredToolPackage
	n := t.native
	if n == nil || n.caller != projectCaller(t.creatorApp) || n.document.Caller != n.caller || t.inspectOnly || t.publicUseOnly || n.document.Project == "" || n.document.Project != n.approval.Revision || !n.live() || t.projectPaused() {
		return empty, errDirectoryDenied
	}
	a, err := t.projectTools.readDocumentApproval(n.caller)
	if err != nil || a != n.document {
		return empty, errDirectoryDenied
	}
	scan := scanToolDirectory(t.projectTools.options.CatalogDirectory)
	p := scan.packages[documentPackage]
	if scan.conflicts[documentPackage] || !validDocument(p) || p.digest != a.Manifest {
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

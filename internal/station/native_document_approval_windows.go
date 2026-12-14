package station

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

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
	Python   string `json:"python_sha256"`
	Revision string `json:"revision"`
	Project  string `json:"project"`
	Manifest string `json:"manifest"`
}
type documentReview struct {
	Python   string `json:"python_sha256,omitempty"`
	Revision string `json:"revision"`
	Review   string `json:"review,omitempty"`
	Manifest string `json:"manifest,omitempty"`
	Approved string `json:"approved,omitempty"`
	Active   bool   `json:"active"`
}

func (s *localProjectTools) documentApprovalPath() string {
	return filepath.Join(stationAuthorityDir(s.home.dataDir), "native-document.json")
}
func (s *localProjectTools) readDocumentApproval() (documentApproval, error) {
	var a documentApproval
	b, err := os.ReadFile(s.documentApprovalPath())
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil || tooltask.Decode(b, &a) != nil || len(a.Revision) != 64 {
		return documentApproval{}, errDirectoryDenied
	}
	return a, nil
}

const pythonIndex = "runtime/python/runtime-manifest.json"

// The embedded interpreter has a separate file index outside plugin.json.
func documentRuntime(p discoveredToolPackage) (string, map[string]string) {
	root, err := workspacefs.OpenPath(p.directory)
	if err != nil {
		return "", nil
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, filepath.FromSlash(pythonIndex))
	if err != nil {
		return "", nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	var index struct {
		Files map[string]string `json:"files"`
	}
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &index) != nil || index.Files["python.exe"] == "" {
		return "", nil
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), index.Files
}

func validDocument(p discoveredToolPackage) bool {
	return p.ID == documentPackage && p.standalone && p.Status == "ready" && p.Files["Tool.exe"] != "" && p.Files["runtime/standalone.py"] != "" && pluginhost.DependencyCompatible(">=0.1.16 <0.2.0", p.Version)
}

func (s *localProjectTools) documentProject(ctx context.Context) string {
	a, err := s.readProjectApproval()
	if err != nil || a.Targets["station"] == "" {
		return ""
	}
	_, key := s.projectOwner()
	current, _ := s.currentProjectBuild()
	if key == "" || a.Owner != key || current == nil || *current != a.Build || projectProbe(ctx, s.projectAccess(a, "station"), a.Targets["station"]) != a.Targets["station"] {
		return ""
	}
	return a.Revision
}
func (s *localProjectTools) reviewDocument(ctx context.Context, v *localProjectToolView, p discoveredToolPackage) {
	a, err := s.readDocumentApproval()
	if err != nil {
		v.Reason = "文档工坊授权记录无法读取，已拒绝接入。"
		return
	}
	r := &documentReview{Revision: a.Revision, Approved: a.Manifest}
	if a.Manifest != "" {
		v.NativeDocument = r
	}
	if v.CatalogState == "duplicate" || !validDocument(p) || v.Native == nil || !v.Native.Verified || !v.Native.DependenciesReady {
		return
	}
	v.NativeDocument = r
	r.Python, _ = documentRuntime(p)
	if r.Python == "" {
		return
	}
	r.Manifest = p.digest
	if project := s.documentProject(ctx); project != "" {
		r.Review = localCheckpointKey("document-read", project, a.Revision, p.digest, r.Python)
		r.Active = a.Project == project && a.Manifest == p.digest && a.Python == r.Python
		if r.Active {
			v.Native.StationAuthorized = true
			if !v.Installed {
				v.BusinessState = "native_read_only"
			}
		}
	}
}

type documentDecision struct {
	Revision string `json:"revision"`
	Action   string `json:"action"`
	Review   string `json:"review,omitempty"`
}

func (s *localProjectTools) decideDocument(ctx context.Context, d documentDecision, active func() bool) error {
	root, err := workspacefs.EnsurePath(filepath.Dir(s.documentApprovalPath()))
	if err != nil {
		return err
	}
	defer root.Close()
	unlock, err := hostfile.Lock(s.documentApprovalPath() + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	a, err := s.readDocumentApproval()
	if err != nil || d.Revision != a.Revision || !active() {
		return errDirectoryDenied
	}
	next := documentApproval{Revision: localCheckpointKey(rand.Text())}
	switch d.Action {
	case "approve":
		scan := scanToolDirectory(s.options.CatalogDirectory)
		p := scan.packages[documentPackage]
		if scan.conflicts[documentPackage] || !validDocument(p) {
			return errDirectoryDenied
		}
		v := nativePreview(p, "plugin.json")
		project := s.documentProject(ctx)
		next.Python, _ = documentRuntime(p)
		if v == nil || !v.Verified || !v.DependenciesReady || project == "" || next.Python == "" || d.Review != localCheckpointKey("document-read", project, a.Revision, p.digest, next.Python) {
			return errDirectoryDenied
		}
		next.Project, next.Manifest = project, p.digest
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
	return hostfile.WritePrivate(s.documentApprovalPath(), raw)
}

func (s *localProjectTools) documentApprovalRoute(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("PUT "+nativeDocumentRoute, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d documentDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		active := func() bool { _, _, ok := owner.Lookup(r); return ok && r.Context().Err() == nil }
		if s.decideDocument(r.Context(), d, active) != nil {
			websession.Fail(w, 409, "未保存。请刷新并核对文档工坊版本及主聊天项目授权。")
			return
		}
		websession.Respond(w, 200, map[string]bool{"saved": true})
	}))
}

func (t *localToolSet) documentPackage(verify bool) (discoveredToolPackage, error) {
	var empty discoveredToolPackage
	n := t.native
	if n == nil || n.caller != "station" || t.creatorApp != "" || t.inspectOnly || t.publicUseOnly || n.document.Project == "" || n.document.Project != n.approval.Revision || !n.live() || t.projectPaused() {
		return empty, errDirectoryDenied
	}
	a, err := t.projectTools.readDocumentApproval()
	if err != nil || a != n.document {
		return empty, errDirectoryDenied
	}
	scan := scanToolDirectory(t.projectTools.options.CatalogDirectory)
	p := scan.packages[documentPackage]
	if scan.conflicts[documentPackage] || !validDocument(p) || p.digest != a.Manifest {
		return empty, errDirectoryDenied
	}
	if py, _ := documentRuntime(p); py == "" || py != a.Python {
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

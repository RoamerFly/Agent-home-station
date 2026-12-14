package station

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/websession"
)

const nativeASRRoute = "/api/local/project-tools/audio-cpp/native"

var asrWorkshop = workshop{"audio-cpp", "transcribe", ">=0.1.3 <0.2.0", "本机语音转写"}

func (s *localProjectTools) inspectASR(ctx context.Context, source string) (asrbridge.Approval, error) {
	dir := s.options.CatalogDirectory
	catalog, e := pluginhost.DiscoverTools(dir)
	if e != nil {
		return asrbridge.Approval{}, asrbridge.ErrAccess
	}
	tool, _ := asrbridge.Discover(dir, catalog)
	return asrbridge.Inspect(ctx, tool, source)
}

func (s *localProjectTools) asrReviewRoute(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("POST "+nativeASRRoute+"/inspect", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Source string `json:"source"`
		}
		if !websession.Decode(w, r, &q) {
			return
		}
		checked, e := s.inspectASR(r.Context(), q.Source)
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		websession.Respond(w, 200, checked)
	}))
}

// The project must never be able to write to its own engine or model.
func (s *localProjectTools) separateASR(a asrbridge.Approval, caller string) bool {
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

func (s *localProjectTools) transcriptPackage(a workshopApproval, project string, sent time.Time) (portablebridge.Package, error) {
	since, e := time.Parse(time.RFC3339Nano, a.Since)
	if e != nil || !sent.After(since) || project == "" || a.Project != project || a.Manifest == "" {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	dir := s.options.CatalogDirectory
	catalog, e := pluginhost.DiscoverTools(dir)
	if e != nil {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	tool, pkg := asrbridge.Discover(dir, catalog)
	if tool != a.ASR.Tool || tool.Descriptor != a.Manifest {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	return pkg, nil
}

func (t *localToolSet) transcriptPackage() (portablebridge.Package, error) {
	n := t.native
	if n == nil || n.asr.Manifest == "" || t.inspectOnly || t.publicUseOnly || !n.live() || n.caller != projectCaller(t.creatorApp) || t.projectPaused() {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	a, e := t.projectTools.readWorkshopApproval(asrWorkshop, n.caller)
	if e != nil || a != n.asr {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	return t.projectTools.transcriptPackage(a, n.approval.Revision, t.requestTime)
}
func (t *localToolSet) callWorkspaceTranscript(ctx context.Context, raw json.RawMessage) (string, error) {
	access, _, e := t.nativeAccess(ctx)
	if e != nil {
		return "", e
	}
	pkg, e := t.transcriptPackage()
	if e != nil {
		return "", e
	}
	release := t.projectTools.markActive(asrWorkshop.id)
	defer release()
	n := t.native
	n.used, n.asrUsed = true, true
	watch := func(c context.Context) error {
		if _, e := t.transcriptPackage(); e != nil {
			return e
		}
		_, _, e := t.nativeAccess(c)
		return e
	}
	in := portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Validate: t.ValidateGenerationSources, Watch: watch}
	return asrbridge.Invoke(ctx, n.asr.ASR, pkg, in, raw)
}

package station

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/projectbridge"
)

const nativeMediaRoute = "/api/local/project-tools/media-understanding/native"

var mediaWorkshop = workshop{"media-understanding", "media", ">=0.2.6 <0.3.0", "媒体理解"}

func (s *localProjectTools) discoverMedia() (portablebridge.Approval, portablebridge.Package) {
	dir := s.options.CatalogDirectory
	catalog, e := pluginhost.DiscoverTools(dir)
	if e != nil {
		return portablebridge.Approval{}, portablebridge.Package{}
	}
	return mediabridge.Discover(dir, catalog)
}

// No caller may store its service credentials inside any readable workspace.
func (s *localProjectTools) mediaSourceAllowed(source string) bool {
	return projectbridge.SeparateDirectory(filepath.Join(s.home.root, "home"), source) &&
		projectbridge.SeparateDirectory(filepath.Join(s.home.root, "WeChat Projects"), source)
}
func (s *localProjectTools) mediaReviewRoute(owner *websession.Store, mux *http.ServeMux) {
	s.workshopApprovalRoute(mediaWorkshop, nativeMediaRoute, owner, mux)
	mux.HandleFunc("POST "+nativeMediaRoute+"/inspect", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Source string `json:"source"`
		}
		if !websession.Decode(w, r, &q) {
			return
		}
		if !s.mediaSourceAllowed(q.Source) {
			websession.Fail(w, 409, "请选择工作站家目录和微信项目目录外的服务配置。")
			return
		}
		tool, _ := s.discoverMedia()
		review, e := mediabridge.Inspect(tool, q.Source)
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		websession.Respond(w, 200, review)
	}))
}

func (s *localProjectTools) mediaPackage(a workshopApproval, project string, sent time.Time) (portablebridge.Package, error) {
	since, e := time.Parse(time.RFC3339Nano, a.Since)
	if e != nil || !sent.After(since) || project == "" || a.Project != project || a.Manifest == "" || !s.mediaSourceAllowed(a.Media.Source) {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	tool, pkg := s.discoverMedia()
	if tool.Descriptor != a.Manifest || tool.Python != a.Python || a.Media.Confirm(tool, filepath.Join(s.home.root, "home"), true) != nil {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	return pkg, nil
}

func (t *localToolSet) workspaceMediaPackage() (portablebridge.Package, error) {
	n := t.native
	if n == nil || n.media.Manifest == "" || t.inspectOnly || t.publicUseOnly || !n.live() || n.caller != projectCaller(t.creatorApp) || t.projectPaused() {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	a, e := t.projectTools.readWorkshopApproval(mediaWorkshop, n.caller)
	if e != nil || a != n.media {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	return t.projectTools.mediaPackage(a, n.approval.Revision, t.requestTime)
}
func (t *localToolSet) callWorkspaceMedia(ctx context.Context, raw json.RawMessage) (string, error) {
	access, _, e := t.nativeAccess(ctx)
	if e != nil {
		return "", e
	}
	pkg, e := t.workspaceMediaPackage()
	if e != nil {
		return "", e
	}
	release := t.projectTools.markActive(mediaWorkshop.id)
	defer release()
	n := t.native
	n.used, n.mediaUsed = true, true
	watch := func(c context.Context) error {
		if _, e := t.workspaceMediaPackage(); e != nil {
			return e
		}
		_, _, e := t.nativeAccess(c)
		return e
	}
	in := portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Validate: t.ValidateGenerationSources, Watch: watch}
	return mediabridge.Invoke(ctx, n.media.Media, pkg, in, raw)
}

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

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/obslaunch"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const nativeProjectRoute = "/api/local/project-tools/project-development/native"

var projectWriteRights = map[string]string{"server_mkdir": "mkdir", "server_write": "create", "server_edit": "edit", "server_delete": "delete", "server_restore": "restore", "delete_directory": "delete_directory", "restore_directory": "restore_directory", "recursive": "recursive",
	projecttask.ProcessRun: "station_execute",
	"server_copy":          "copy_file", "server_move": "move_file", "server_rename": "rename_file",
	"copy_directory": "copy_directory", "move_directory": "move_directory", "rename_directory": "rename_directory",
	"permanent_file": "permanent_file", "permanent_directory": "permanent_directory", "permanent_recursive": "permanent_recursive",
}

// Rebuild old approvals with their original ordered registry operations.
// Starting with 0.1.19 file grants never authorize an empty directory.
func stationRight(version, op string) string {
	right := projectWriteRights[op]
	if (op == "server_delete" || op == "server_restore") && pluginhost.DependencyCompatible(">=0.1.19 <0.2.0", version) {
		return right + "_file"
	}
	return right
}

var projectQueries = []string{"server_status", "server_list", "server_read", "server_search"}

type projectBuild struct {
	CanRun         bool   `json:"can_run,omitempty"`
	CanTransfer    bool   `json:"can_transfer,omitempty"`
	CanPurge       bool   `json:"can_purge,omitempty"`
	CanDeleteTree  bool   `json:"can_delete_tree,omitempty"`
	CanRestoreTree bool   `json:"can_restore_tree,omitempty"`
	CanDelete      bool   `json:"can_delete,omitempty"`
	CanRestore     bool   `json:"can_restore,omitempty"`
	CanWrite       bool   `json:"can_write,omitempty"`
	Version        string `json:"version"`
	Manifest       string `json:"manifest_sha256"`
	Binary         string `json:"exe_sha256"`
}

type projectApproval struct {
	// WeChat roots are derived from each verified incoming conversation, never
	// from the local chat workspace. Pin the earliest eligible message.
	WechatSince string              `json:"wechat_since,omitempty"`
	Writes      map[string][]string `json:"writes,omitempty"`
	Revision    string              `json:"revision"`
	Owner       string              `json:"owner"`
	Build       projectBuild        `json:"build"`
	Targets     map[string]string   `json:"targets"` // caller -> exact directory registry version
}

type projectReview struct {
	WechatAvailable bool                 `json:"wechat_available,omitempty"`
	WechatWrites    []wechatProjectEntry `json:"wechat_writes,omitempty"`
	ProcessEnabled  bool                 `json:"process_enabled,omitempty"`
	TaskControls    bool                 `json:"task_controls,omitempty"`
	Writes          map[string][]string  `json:"writes,omitempty"`
	Revision        string               `json:"revision"`
	Candidate       *projectBuild        `json:"candidate,omitempty"`
	Approved        *projectBuild        `json:"approved,omitempty"`
	Targets         []string             `json:"targets"`
	Active          []string             `json:"active"`
	Review          string               `json:"review,omitempty"`
}

type projectDecision struct {
	Writes   map[string][]string `json:"writes,omitempty"`
	Revision string              `json:"revision"`
	Action   string              `json:"action"`
	Review   string              `json:"review,omitempty"`
	Targets  []string            `json:"targets,omitempty"`
}

func (s *localProjectTools) approvalPath() string {
	return filepath.Join(stationAuthorityDir(s.home.dataDir), "native-project.json")
}

func (s *localProjectTools) readProjectApproval() (projectApproval, error) {
	var a projectApproval
	data, err := os.ReadFile(s.approvalPath())
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil || tooltask.Decode(data, &a) != nil || len(a.Revision) != 64 {
		return projectApproval{}, errDirectoryDenied
	}
	return a, nil
}

func projectCandidate(p discoveredToolPackage, v *nativeComponentStatus) *projectBuild {
	// InspectNative already checked the file index, standalone CLI protocol and entry.
	if v == nil || !v.Verified || !v.DependenciesReady || p.ID != projecttask.ID || p.Runtime.Transport != "native-cli" ||
		p.Runtime.Entrypoint != "Tool.exe" || !pluginhost.DependencyCompatible("^0.1.0", v.Version) ||
		!slices.Contains(p.Permissions, "workspace.read") {
		return nil
	}
	for _, op := range projectQueries {
		if !slices.Contains(v.Capabilities, op) {
			return nil
		}
	}
	build := &projectBuild{Version: v.Version, Manifest: p.digest, Binary: p.Files["Tool.exe"]}
	build.CanWrite = pluginhost.DependencyCompatible(">=0.1.16 <0.2.0", v.Version) && slices.Contains(p.Permissions, "workspace.write")
	for _, op := range []string{"server_mkdir", "server_write", "server_edit"} {
		build.CanWrite = build.CanWrite && slices.Contains(v.Capabilities, op)
	}
	if build.CanWrite && pluginhost.DependencyCompatible(">=0.1.18 <0.2.0", v.Version) {
		build.CanDelete = slices.Contains(v.Capabilities, "server_delete")
		build.CanRestore = slices.Contains(v.Capabilities, "server_restore")
	}
	if pluginhost.DependencyCompatible(">=0.1.19 <0.2.0", v.Version) {
		build.CanDeleteTree = build.CanDelete && slices.Contains(v.Capabilities, "server_delete_preview")
		build.CanRestoreTree = build.CanRestore
		build.CanPurge = build.CanDeleteTree && pluginhost.DependencyCompatible(">=0.1.20 <0.2.0", v.Version)
	}
	build.CanTransfer = build.CanWrite && pluginhost.DependencyCompatible(">=0.1.21 <0.2.0", v.Version)
	for _, op := range []string{"server_copy", "server_copy_preview", "server_move", "server_rename"} {
		build.CanTransfer = build.CanTransfer && slices.Contains(v.Capabilities, op)
	}
	build.CanRun = build.CanWrite && pluginhost.DependencyCompatible(">=0.1.22 <0.2.0", v.Version) && slices.Contains(p.Permissions, "process.execute") &&
		slices.Contains(v.Capabilities, "server_copy_preview") && slices.Contains(v.Capabilities, projecttask.ProcessRun) && slices.Contains(v.Capabilities, projecttask.ProcessRead)
	return build
}

func (b projectBuild) permits(op string) bool {
	if !b.CanWrite {
		return false
	}
	switch op {
	case projecttask.ProcessRun:
		return b.CanRun
	case "server_copy", "server_move", "server_rename", "copy_directory", "move_directory", "rename_directory":
		return b.CanTransfer
	case "server_delete":
		return b.CanDelete
	case "server_restore":
		return b.CanRestore
	case "delete_directory":
		return b.CanDeleteTree
	case "restore_directory":
		return b.CanRestoreTree
	case "permanent_file", "permanent_directory", "permanent_recursive":
		return b.CanPurge
	case "recursive":
		return b.CanDeleteTree || b.CanRestoreTree || b.CanTransfer || b.CanRun
	default:
		return projectWriteRights[op] != ""
	}
}

func (s *localProjectTools) currentProjectBuild() (*projectBuild, string) {
	return s.findProjectBuild(false)
}

func (s *localProjectTools) findProjectBuild(control bool) (*projectBuild, string) {
	scan := scanCatalog(s.options.CatalogDirectory, "plugin.json", control)
	p, ok := scan.packages[projecttask.ID]
	if !ok || scan.conflicts[projecttask.ID] {
		return nil, ""
	}
	return projectCandidate(p, nativePreview(p, "plugin.json")), filepath.Join(p.directory, "Tool.exe")
}

func (s *localProjectTools) projectOwner() (*localWorkspaceAccess, string) {
	r, err := s.home.identity.Read()
	if err != nil || r.LocalOwner == nil || !r.LocalOwner.HomeAccess || !s.grants.View().Files {
		return nil, ""
	}
	home, err := s.home.directory(r)
	if err != nil {
		return nil, ""
	}
	return &localWorkspaceAccess{home: s.home, fishID: r.FishID, ownerID: r.LocalOwner.ID}, localCheckpointKey(r.FishID, r.LocalOwner.ID, r.LocalOwner.Revision, home)
}

func projectCaller(app string) string {
	if app == "" {
		return "station"
	}
	return app
}

func (s *localProjectTools) projectAccess(a projectApproval, caller string) projecttask.Access {
	session := localCheckpointKey("station-project-v1", a.Owner, a.Revision, caller)
	return projecttask.Access{Caller: caller, Session: session, State: filepath.Join(stationAuthorityDir(s.home.dataDir), "native-project", session)}
}

func projectProbe(ctx context.Context, access projecttask.Access, expected string) string {
	probe := tooltask.Request{Protocol: tooltask.Protocol, Caller: access.Caller, Tool: projecttask.ID, Action: "query", TaskID: "check", Operation: "server_status", Parameters: json.RawMessage("{}")}
	reply := access.QueryAt(ctx, probe, expected)
	page, ok := reply.Result.(agenthost.DirectoryPage)
	if reply.State != "completed" || !ok || len(page.Directories) != 1 || page.Directories[0].ID != "projects" {
		return ""
	}
	return reply.Authorization
}

func (s *localProjectTools) reviewProject(ctx context.Context, view *localProjectToolView, p discoveredToolPackage) {
	if view.ID == externalWorkshop.id {
		s.reviewExternal(view, p)
		return
	}
	if view.ID == comfyWorkshop.id || view.ID == musicWorkshop.id {
		s.reviewComfy(view, p)
		return
	}
	if view.ID == rvcWorkshop.id {
		s.reviewWorkshop(ctx, rvcWorkshop, view, p)
		return
	}
	if view.ID == voiceWorkshop.id {
		s.reviewWorkshop(ctx, voiceWorkshop, view, p)
		return
	}
	if view.ID == mediaWorkshop.id {
		s.reviewWorkshop(ctx, mediaWorkshop, view, p)
		return
	}
	if view.ID == asrWorkshop.id {
		s.reviewWorkshop(ctx, asrWorkshop, view, p)
		s.reviewWorkshop(ctx, ttsWorkshop, view, p)
		return
	}
	if reader, ok := readerWorkshops[view.ID]; ok {
		s.reviewWorkshop(ctx, reader, view, p)
		return
	}
	if view.ID == documentPackage {
		s.reviewWorkshop(ctx, documentWorkshop, view, p)
		s.reviewWorkshop(ctx, documentOutputWorkshop, view, p)
		return
	}
	if view.ID == audioPackage {
		s.reviewWorkshop(ctx, audioWorkshop, view, p)
		return
	}
	if view.ID != projecttask.ID {
		return
	}
	a, err := s.readProjectApproval()
	if err != nil {
		view.Reason = "独立项目工具授权记录不可读，已拒绝接入并保留原文件。"
		return
	}
	candidate := projectCandidate(p, view.Native)
	if candidate == nil && len(a.Targets) == 0 && a.Revision == "" {
		return
	}
	v := &projectReview{WechatAvailable: candidate != nil && pluginhost.DependencyCompatible(">=0.1.21 <0.2.0", candidate.Version), Revision: a.Revision, Candidate: candidate, ProcessEnabled: s.grants.View().Process}
	view.NativeProject = v
	_, key := s.projectOwner()
	if key != "" && candidate != nil {
		v.Review = localCheckpointKey(key, a.Revision, *candidate)
	}
	if key != "" {
		v.WechatWrites, _ = s.wechatProjectHistory(key, "", nil, nil)
	}
	if len(a.Targets) == 0 {
		return
	}
	v.Approved = &a.Build
	v.TaskControls = a.Build.supportsTaskControl()
	v.Writes = a.Writes
	for caller, version := range a.Targets {
		v.Targets = append(v.Targets, caller)
		if key == "" || key != a.Owner || candidate == nil || *candidate != a.Build || version == "" {
			continue
		}
		if caller == "wechat" {
			if version != a.WechatSince || !v.WechatAvailable {
				continue
			}
		} else if projectProbe(ctx, s.projectAccess(a, caller), version) != version {
			continue
		}
		v.Active = append(v.Active, caller)
	}
	slices.Sort(v.Active)
	slices.Sort(v.Targets)
	if len(v.Active) > 0 {
		view.Native.StationAuthorized = true
		if !view.Installed {
			view.BusinessState = "native_read_only"
			for _, caller := range v.Active {
				if len(a.Writes[caller]) > 0 {
					view.BusinessState = "native_file_access"
				}
			}
		}
	}
}

// New delegations are unreachable until the private approval is replaced.
// A fresh session for each decision also invalidates earlier in-flight turns.
func (s *localProjectTools) retireProject(a projectApproval) {
	for caller := range a.Targets {
		if caller == "wechat" {
			continue
		}
		access := s.projectAccess(a, caller)
		access.Caller, access.Session = "local-owner", ""
		_ = access.Change("projects", "", nil, true)
	}
}

func (s *localProjectTools) decideProject(ctx context.Context, d projectDecision, active func() bool) error {
	root, err := workspacefs.EnsurePath(filepath.Dir(s.approvalPath()))
	if err != nil {
		return err
	}
	defer root.Close()
	unlock, err := hostfile.Lock(s.approvalPath() + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	old, err := s.readProjectApproval()
	if err != nil || old.Revision != d.Revision || !active() {
		return errDirectoryDenied
	}
	next := projectApproval{Revision: localCheckpointKey(rand.Text()), Targets: map[string]string{}}
	committed := false
	defer func() {
		if !committed {
			s.retireProject(next)
		}
	}()
	switch d.Action {
	case "approve":
		access, key := s.projectOwner()
		candidate, _ := s.currentProjectBuild()
		if access == nil || candidate == nil || len(d.Targets) == 0 || d.Review != localCheckpointKey(key, old.Revision, *candidate) {
			return errDirectoryDenied
		}
		next.Owner, next.Build = key, *candidate
		for caller, ops := range d.Writes {
			if !candidate.CanWrite || !slices.Contains(d.Targets, caller) || len(ops) == 0 {
				return errDirectoryDenied
			}
			if slices.Contains(ops, "permanent_recursive") && !slices.Contains(ops, "permanent_directory") {
				return errDirectoryDenied
			}
			run := slices.Contains(ops, projecttask.ProcessRun)
			if run && (caller != "station" || !s.grants.View().Process || !slices.Contains(ops, "recursive")) {
				return errDirectoryDenied
			}
			if !run && slices.Contains(ops, "recursive") && !slices.Contains(ops, "delete_directory") && !slices.Contains(ops, "restore_directory") && !projectTransferTree(ops) {
				return errDirectoryDenied
			}
			for i, op := range ops {
				if !candidate.permits(op) || slices.Contains(ops[:i], op) || caller == "wechat" && !wechatFileRight(op) {
					return errDirectoryDenied
				}
			}
		}
		next.Writes = d.Writes
		for _, caller := range d.Targets {
			if next.Targets[caller] != "" || !slices.Contains([]string{"station", "bilibili", "douyin", "wechat"}, caller) {
				return errDirectoryDenied
			}
			if caller == "wechat" {
				if !pluginhost.DependencyCompatible(">=0.1.21 <0.2.0", candidate.Version) {
					return errDirectoryDenied
				}
				next.WechatSince = time.Now().UTC().Format(time.RFC3339Nano)
				next.Targets[caller] = next.WechatSince
				continue
			}
			rights := []string{"list", "read", "search"}
			for _, op := range d.Writes[caller] {
				rights = append(rights, stationRight(candidate.Version, op))
			}
			access.appID = caller
			if caller == "station" {
				access.appID = ""
			}
			grant, err := access.resolve()
			if err != nil {
				return err
			}
			delegated := s.projectAccess(next, caller)
			owner := projecttask.Access{Caller: "local-owner", State: delegated.State}
			if err := owner.Change("projects", filepath.Join(grant.Directory, "projects"), rights, false); err != nil {
				return err
			}
			next.Targets[caller] = ""
			if err := delegated.Change("projects", "", rights, false); err != nil {
				return err
			}
			version := projectProbe(ctx, delegated, "")
			if version == "" {
				return errDirectoryDenied
			}
			next.Targets[caller] = version
		}
		current, _ := s.currentProjectBuild()
		if _, k := s.projectOwner(); k != key || current == nil || *current != next.Build {
			return errDirectoryDenied
		}
	case "disable":
		if len(d.Targets) != 0 || len(d.Writes) != 0 || d.Review != "" || len(old.Targets) == 0 {
			return errDirectoryDenied
		}
	default:
		return errDirectoryDenied
	}
	raw, err := json.Marshal(next)
	if err != nil || ctx.Err() != nil || !active() {
		return errDirectoryDenied
	}
	if err = hostfile.WritePrivate(s.approvalPath(), raw); err != nil {
		return err
	}
	committed = true
	s.retireProject(old)
	s.indexLegacyProject(ctx, old)
	return nil
}

func (s *localProjectTools) projectApprovalRoutes(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("POST /api/local/project-tools/obs-preview/window", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var q obslaunch.Request
		if !websession.Decode(w, r, &q) {
			return
		}
		result, e := obslaunch.Handle(r.Context(), s.options.CatalogDirectory, q, func() bool {
			_, _, ok := owner.Lookup(r)
			return ok && r.Context().Err() == nil
		})
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		websession.Respond(w, 200, result)
	}))
	s.comfyApprovalRoutes(owner, mux)
	s.externalRoutes(owner, mux)
	for _, reader := range readerWorkshops {
		s.workshopApprovalRoute(reader, "/api/local/project-tools/"+reader.id+"/native", owner, mux)
	}
	s.workshopApprovalRoute(asrWorkshop, nativeASRRoute, owner, mux)
	s.workshopApprovalRoute(ttsWorkshop, nativeTTSRoute, owner, mux)
	s.asrReviewRoute(owner, mux)
	s.audioResourceRoutes(owner, mux)
	s.mediaReviewRoute(owner, mux)
	s.workshopApprovalRoute(documentWorkshop, nativeDocumentRoute, owner, mux)
	s.workshopApprovalRoute(documentOutputWorkshop, nativeDocumentOutputRoute, owner, mux)
	s.workshopApprovalRoute(audioWorkshop, nativeAudioRoute, owner, mux)
	mux.HandleFunc("PUT "+nativeProjectRoute, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d projectDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		active := func() bool { _, _, ok := owner.Lookup(r); return ok && r.Context().Err() == nil }
		if s.decideProject(r.Context(), d, active) != nil {
			websession.Fail(w, 409, "未保存。请刷新后核对版本、登录、家目录和文件授权。")
			return
		}
		websession.Respond(w, 200, map[string]bool{"saved": true})
	}))
}

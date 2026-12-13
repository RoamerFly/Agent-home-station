package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"

	"wechat-bot/internal/pluginhost"
)

// Keep deployment paths and credentials on the settings side of the host.
// A resource root is an argument to project_comfy_files, never a process mount.
type comfyResource struct {
	Root       string   `json:"root"`
	Path       string   `json:"path,omitempty"`
	Source     string   `json:"source"`
	Operations []string `json:"operations"`
}

type comfyResourceView struct {
	Tool          string          `json:"tool"`
	PackageDigest string          `json:"package_digest"`
	Authorization string          `json:"authorization_version"`
	Directories   []comfyResource `json:"directories"`
}

type comfyResourceEvidence struct {
	grant   localWorkspaceGrant
	version string
}

func (e localComfyInvocation) resourceVersion(deployment string) string {
	return localCheckpointKey("comfy-resources-v1", localFileCheckpointGrant(e.grant), e.tool.grants.Revision, e.installed.Digest, e.installed.Revision, e.configRevision, deployment)
}

func (s *localProjectTools) comfyRegistrationRevision() string {
	data, err := localComfyServiceReadRegular(stationToolRegistrationPath(s.home.dataDir, localComfyRegistrationFile), localComfyMaxManifest)
	if errors.Is(err, os.ErrNotExist) {
		return "unconfigured"
	}
	if err != nil {
		return "unavailable"
	}
	return localComfyDigest(data)
}

func (e localComfyInvocation) resources() comfyResourceView {
	view := comfyResourceView{Tool: localComfyFilesTool, PackageDigest: e.installed.Digest}
	dep, err := e.tool.projectTools.readComfyDeployment()
	if err == nil && dep.Configured && dep.Configuration != nil {
		view.Directories = append(view.Directories, comfyResource{"workflows", "", "registered_workflows", []string{"list", "read"}}, comfyResource{"models", "", "models", []string{"list", "metadata"}})
		if dep.Configuration.ModelLibrary != "" {
			view.Directories = append(view.Directories, comfyResource{"model_library", "", "model_library", []string{"list", "metadata"}})
		}
	}
	view.Directories = append(view.Directories, comfyResource{"home", "templates/comfyui", "workspace_workflows", []string{"list", "read", "write", "register"}}, comfyResource{"home", "Temp", "workflow_drafts", []string{"list", "read", "write"}})
	view.Authorization = e.resourceVersion(e.tool.projectTools.comfyRegistrationRevision())
	return view
}

func (t *localToolSet) comfyDirectoryView(ctx context.Context, g localWorkspaceGrant) *comfyResourceView {
	s := t.projectTools
	if s == nil || s.comfy == nil || t.run == nil || !t.run.Tracked || !t.grants.Media || !t.grants.Files || t.inspectOnly || t.comfySharedOnly || t.publicUseOnly {
		return nil
	}
	host, err := s.forFish(g.FishID)
	if err != nil {
		return nil
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localComfyPackage, capability: localComfyCapability})
	if err != nil {
		return nil
	}
	cfg, err := host.store.Configuration(ctx, localComfyPackage)
	if err != nil {
		return nil
	}
	e := localComfyInvocation{tool: t, grant: g, host: host, installed: installed, configRevision: strconv.Itoa(cfg.Revision)}
	view := e.resources()
	if err := e.rememberResources(ctx); err != nil {
		return nil
	}
	return &view
}

func (ev comfyResourceEvidence) check(ctx context.Context, t *localToolSet) error {
	if ctx.Err() != nil || t.publications == nil || t.projectTools == nil || !t.access.current(ev.grant) {
		return errDirectoryDenied
	}
	now, err := t.publications.grants.load()
	if err != nil || !now.Media || now.Revision != t.grants.Revision {
		return errDirectoryDenied
	}
	host, err := t.projectTools.forFish(ev.grant.FishID)
	if err != nil {
		return errDirectoryDenied
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localComfyPackage, capability: localComfyCapability})
	if err != nil {
		return errDirectoryDenied
	}
	cfg, err := host.store.Configuration(ctx, localComfyPackage)
	if err != nil {
		return errDirectoryDenied
	}
	e := localComfyInvocation{tool: t, grant: ev.grant, host: host, installed: installed, configRevision: strconv.Itoa(cfg.Revision)}
	if ev.version != e.resourceVersion(t.projectTools.comfyRegistrationRevision()) {
		return errDirectoryDenied
	}
	return nil
}

func (e localComfyInvocation) rememberResources(ctx context.Context) error {
	ev := comfyResourceEvidence{e.grant, e.resourceVersion(e.tool.projectTools.comfyRegistrationRevision())}
	if prior := e.tool.comfyEvidence; prior != nil && *prior != ev {
		return errDirectoryDenied
	}
	if err := ev.check(ctx, e.tool); err != nil {
		return err
	}
	e.tool.comfyEvidence = &ev
	return nil
}

func (e localComfyInvocation) resourceCall(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if err := e.rememberResources(ctx); err != nil {
		return "", err
	}
	var value string
	var err error
	switch name {
	case localComfyModelsTool:
		value, err = e.tool.projectTools.comfyModels(ctx, e.grant.FishID, raw)
	case localComfyFilesTool:
		value, err = e.comfyFiles(ctx, raw)
	case localComfyRegisterTool:
		deployment, _, check := e.tool.projectTools.comfyShared(ctx, e.grant.FishID)
		if check != nil {
			return "", check
		}
		err = e.tool.files.withFileGrant(ctx, e.grant, func() error {
			var registerErr error
			value, registerErr = comfyRegister(ctx, e.grant.Directory, deployment.WorkflowRoot, raw)
			return registerErr
		})
	default:
		return "", errDirectoryDenied
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return "", errors.New("ComfyUI 文件不可用，请核对授权目录和相对路径")
		}
		return "", err
	}
	if err := e.tool.comfyEvidence.check(ctx, e.tool); err != nil {
		return "", err
	}
	return value, nil
}

// The trusted compatibility client derives Scope from the WeChat account,
// conversation and initiating sender. Never accept these fields in model args.
// LegacyJob is a single pre-upgrade run proven by the worker's task ledger.
type comfyCaller struct {
	Scope     string `json:"wechat_scope,omitempty"`
	LegacyJob string `json:"legacy_job_id,omitempty"`
}

func (c comfyCaller) valid(app, action, id string) bool {
	if c.Scope == "" {
		return c.LegacyJob == ""
	}
	if app != "" || !validLocalRVCHex(c.Scope, 64) {
		return false
	}
	switch action {
	case "run":
		return c.LegacyJob == ""
	case "job", "artifact":
		return c.LegacyJob == "" || validLocalRVCHex(c.LegacyJob, 64) && (id == "" || c.LegacyJob == id)
	default:
		return false
	}
}

// Earlier jobs used the local owner as the plugin thread even for creator
// chats. The durable request source carries the originating conversation.
func (c comfyCaller) allows(job pluginhost.Job, thread string) bool {
	var args localComfyJobInput
	if json.Unmarshal(job.Arguments, &args) != nil {
		return false
	}
	if c.Scope != args.WechatScope {
		if c.Scope == "" || args.WechatScope != "" || job.ID != c.LegacyJob || !strings.HasPrefix(args.Trace, "wechat-comfy-") || !validLocalRVCHex(strings.TrimPrefix(args.Trace, "wechat-comfy-"), 64) {
			return false
		}
	}
	if args.Origin != nil && args.Origin.Thread != "" {
		return args.Origin.Thread == thread
	}
	return job.Context.Thread == thread
}

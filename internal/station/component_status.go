package station

import (
	"context"
	"errors"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
)

// Native previews are independent of both the editable checkout and host
// installation. Integrity describes the indexed files, never trust or login.
type nativeComponentStatus struct {
	Version           string   `json:"version,omitempty"`
	Verified          bool     `json:"verified"`
	Issue             string   `json:"issue,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
	DependenciesReady bool     `json:"dependencies_ready"`
	StationAuthorized bool     `json:"station_authorized"`
}

func (v *nativeComponentStatus) catalogState() string {
	if !v.Verified {
		return "invalid"
	}
	return "standalone"
}

func nativePreview(source discoveredToolPackage, descriptor string) *nativeComponentStatus {
	if source.Runtime.Transport != "native-cli" {
		return nil
	}
	return inspectNativePreview(source, descriptor)
}

// This is a read-only host preflight. Dispatch still checks each request,
// resource, caller and backend. Never infer a grant from a directory entry.
func (s *localProjectTools) hostPreflight(ctx context.Context, host *localProjectToolHost, item pluginhost.InstalledPackage, view *localProjectToolView) {
	view.InstalledVersion = item.Package.Version
	view.Transport = item.Package.Runtime.Transport
	record, err := s.home.identity.Read()
	view.Authorized = err == nil && record.LocalOwner != nil && record.LocalOwner.HomeAccess && record.FishID == host.store.Account() && subsetToolGrants(item.Package.Permissions, item.Permissions)
	caps, capsErr := host.store.Capabilities(ctx, view.ID)
	for _, c := range caps {
		if c.Implementation == "migration-pending" {
			view.PendingCapabilities = append(view.PendingCapabilities, c.ID)
		}
		if c.Implementation == "ready" && c.Discoverable {
			view.DeclaredCapabilities = append(view.DeclaredCapabilities, c.ID)
		}
	}
	if host.controller != nil {
		err := host.controller.CheckEnableOnDemand(ctx, view.ID, item.Revision)
		view.DependenciesReady = err == nil
		var dep *pluginruntime.DependencyError
		if errors.As(err, &dep) {
			view.DependencyIssue = dep.Code
			view.DependencyID = dep.Dependency
		}
	}
	switch {
	case !item.Enabled:
		view.BusinessState = "disabled"
	case !view.Authorized:
		view.BusinessState = "permission_missing"
	case capsErr != nil:
		view.BusinessState = "capabilities_invalid"
	case item.Package.Status == "migration-pending" || len(view.DeclaredCapabilities) == 0 && len(view.PendingCapabilities) > 0:
		view.BusinessState = "migration_pending"
	case !view.DependenciesReady:
		view.BusinessState = "dependencies_unavailable"
	case !view.RuntimeReady:
		view.BusinessState = "runtime_missing"
	case view.State == "failed":
		view.BusinessState = "failed"
	case item.Package.Status != "ready" || len(view.DeclaredCapabilities) == 0:
		view.BusinessState = "no_discoverable_capability"
	default:
		view.BusinessState = "request_check_required"
	}
}

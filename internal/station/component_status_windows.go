package station

import (
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

func inspectNativePreview(source discoveredToolPackage, descriptor string) *nativeComponentStatus {
	root, err := workspacefs.OpenPath(source.directory)
	if err != nil {
		return &nativeComponentStatus{Issue: "unreadable_directory"}
	}
	defer root.Close()
	inspect := pluginhost.InspectNative
	if source.standalone && source.Runtime.Transport != "native-cli" {
		inspect = pluginhost.InspectStandalone
	}
	row, issue := inspect(root, descriptor, source.digest)
	if issue != "" {
		return &nativeComponentStatus{Issue: issue}
	}
	v := &nativeComponentStatus{Version: row.Version, Verified: true}
	// Only report self-contained capabilities. Optional delegation is checked
	// by the standalone caller at the point where it selects an approved tool.
	if len(row.Dependencies) > 0 {
		v.Issue = "requires_dependency_check"
		return v
	}
	v.DependenciesReady = true
	if row.Status == "ready" {
		for _, c := range row.Capabilities {
			if c.Implementation == "ready" && c.Discoverable {
				v.Capabilities = append(v.Capabilities, c.ID)
			}
		}
	}
	if len(v.Capabilities) == 0 {
		v.Issue = "no_discoverable_capability"
	}
	return v
}

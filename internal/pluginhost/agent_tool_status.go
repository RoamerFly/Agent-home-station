package pluginhost

import (
	"encoding/json"
	"errors"
)

// AgentBackend reports availability, never the owner settings used to reach
// the backend. Route IDs from external manifests are not display labels.
type AgentBackend struct {
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}

func backendForAgent(name, kind, state string) AgentBackend {
	switch name {
	case "本机后端", "语音与音轨识别", "视觉观察", "OBS WebSocket", "公共搜索", "DeepSeek 搜索", "公开链接读取", "同步 HTTP 连接", "异步 Job 和 Poll", "MCP 连接", "外部工具包":
	default:
		name = ""
	}
	switch kind {
	case "api", "local", "loopback", "web", "package", "mcp":
	default:
		kind = "unknown"
	}
	switch state {
	case "missing", "configured", "unreadable", "declared":
	default:
		state = "unknown"
	}
	return AgentBackend{name, kind, state}
}

func AgentBackends(backends []ToolBackendView) []AgentBackend {
	var out []AgentBackend
	for _, b := range backends {
		out = append(out, backendForAgent(b.Name, b.Kind, b.State))
	}
	return out
}

// Older workstations return the entire settings view. Apply the same allowlist
// at the receiving end, including to lifecycle change receipts.
func (b *AgentBackend) UnmarshalJSON(raw []byte) error {
	type wire AgentBackend
	var v wire
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*b = backendForAgent(v.Name, v.Kind, v.State)
	return nil
}

// AgentNativeTool reports the standalone preview separately from the host installation.
type AgentNativeTool struct {
	Version           string   `json:"version,omitempty"`
	Verified          bool     `json:"verified"`
	Issue             string   `json:"issue,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
	DependenciesReady bool     `json:"dependencies_ready"`
	StationAuthorized bool     `json:"station_authorized"`
}

// All strings here are package identity, declared interface metadata or
// host state codes. Private configuration, file paths, arbitrary error text,
// workflow parameters and voice lists belong to separate authorized APIs.
type AgentToolStatus struct {
	Native               *AgentNativeTool `json:"native,omitempty"`
	PackageVersion       string           `json:"package_version,omitempty"`
	PackageDigest        string           `json:"package_digest,omitempty"`
	CatalogAvailable     bool             `json:"catalog_available"`
	ExecutionHost        string           `json:"execution_host,omitempty"`
	ID                   string           `json:"id"`
	Name                 string           `json:"name"`
	Installed            bool             `json:"installed"`
	Enabled              bool             `json:"enabled"`
	Busy                 bool             `json:"busy"`
	Revision             int              `json:"revision"`
	State                string           `json:"state"`
	RuntimeReady         bool             `json:"runtime_ready"`
	DirectoryPackage     bool             `json:"directory_package"`
	ExternalPackage      bool             `json:"external_package"`
	Authorized           bool             `json:"authorized"`
	DependenciesReady    bool             `json:"dependencies_ready"`
	BusinessState        string           `json:"business_state,omitempty"`
	CatalogState         string           `json:"catalog_state,omitempty"`
	InstalledDigest      string           `json:"installed_digest,omitempty"`
	InstalledVersion     string           `json:"installed_version,omitempty"`
	DeclaredCapabilities []string         `json:"declared_capabilities,omitempty"`
	PendingCapabilities  []string         `json:"pending_capabilities,omitempty"`
	Transport            string           `json:"installed_transport,omitempty"`
	UpdateAvailable      bool             `json:"update_available"`
	Backends             []AgentBackend   `json:"backends,omitempty"`
}

type agentToolChange struct {
	Tool        AgentToolStatus `json:"tool"`
	RepairState string          `json:"repair_state,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	NextAction  string          `json:"next_action,omitempty"`
}

func AgentToolChange(raw []byte, id string) (string, error) {
	var reply agentToolChange
	if json.Unmarshal(raw, &reply) != nil || reply.Tool.ID == "" || reply.Tool.ID != id {
		return "", errors.New("station_tool_receipt_invalid")
	}
	reply.Tool.ExecutionHost = "station"
	switch reply.RepairState {
	case "", "ready", "restarted", "busy", "failed", "needs_installation", "disabled", "needs_configuration":
	default:
		reply.RepairState = "unknown"
	}
	switch reply.Reason {
	case "", "tool_not_installed", "tool_disabled", "tool_has_active_work", "start_failed", "runtime_not_ready", "plugin_dependency_missing", "plugin_configuration_required", "plugin_dependency_not_enabled", "plugin_authorization_required":
	default:
		reply.Reason = "check_tool_configuration"
	}
	switch reply.NextAction {
	case "ask_owner_to_install_dependency", "configure_or_enable_dependency", "check_tool_status_and_configuration", "ask_owner_to_install", "enable_tool", "configure_tool", "wait_until_idle_then_repair":
	default:
		reply.NextAction = ""
	}
	out, err := json.Marshal(reply)
	return string(out), err
}

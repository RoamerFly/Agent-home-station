package admin

import (
	"context"
	"encoding/json"
	"strings"

	"wechat-bot/internal/companion"
)

func (p *permittedTools) hasOfficialRateProject(ctx context.Context) bool {
	query := p.trace.RequestedText
	if query == "" {
		query = companion.UserRequestText(p.trace.Text)
	}
	if !strings.Contains(query, "汇率") && !strings.Contains(query, "牌价") && !strings.Contains(query, "兑人民币") {
		return false
	}
	if !p.agentToolsAllowed() || !p.workspaceExecutionAllowed() || !p.serviceWebAllowed("web.read") || p.installedWebCapability(ctx, "web.read") != nil {
		return false
	}
	available := map[string]bool{}
	for _, tool := range p.projectPluginTools(ctx) {
		available[tool.Name] = true
	}
	if !available["project_read"] || !available["server_write"] || !(available["server_windows_process"] || available["server_exec"]) {
		return false
	}
	rows, _, err := readProjectManifests(ctx, p.executionContext().Public, "official-rate", true)
	if err != nil || len(rows) != 1 {
		return false
	}
	var registration struct {
		ID, Entry string
	}
	return json.Unmarshal(rows[0], &registration) == nil && registration.ID == "official-rate" && registration.Entry == "projects/official-rate"
}

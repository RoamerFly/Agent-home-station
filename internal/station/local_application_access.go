package station

import (
	"context"
	"net/http"
	"strings"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

// The registration and power switch are prerequisites, not a platform grant.
// Never open the browser, inspect content or start a worker to answer this.
func (h *localChatService) applicationSwitch(id string) string {
	if h == nil {
		return "unavailable"
	}
	if _, ok := h.applications.Lookup(id); !ok {
		return "not_registered"
	}
	switch id {
	case "wechat":
		if h.wechat != nil {
			return h.wechat.appPower().state()
		}
	case "bilibili":
		if h.home != nil && h.home.biliWorkbench != nil {
			return h.home.biliWorkbench.powerState()
		}
	case "douyin":
		if h.home != nil {
			record, err := h.home.douyinRegistration()
			if err != nil || record.Detached {
				return "unavailable"
			}
			if record.Paused {
				return "off"
			}
			if record.Profile == "" || record.ConfirmedAt == "" {
				return "not_connected"
			}
		}
	}
	return "on"
}

func (h *localChatService) applicationEnabled(id string) bool {
	switch h.applicationSwitch(id) {
	case "on", "not_connected":
		return true // local preparation still works before login
	}
	return false
}

func creatorScope(in companion.Input) string {
	for _, app := range []string{"bilibili", "douyin"} {
		if in.Sender != "" && in.Thread == companion.LocalCreatorThread(in.Sender, app) {
			return app
		}
	}
	return ""
}

func (t *localToolSet) allowsApplication(id string) bool {
	return !t.publicUseOnly && t.publications != nil && (t.creatorApp == "" || t.creatorApp == id) && t.publications.applicationEnabled(id)
}

func (t *localToolSet) allowsDraft(id string) bool {
	if id == "" {
		return t.creatorApp == "" && !t.publicUseOnly
	}
	return t.allowsApplication(id)
}

func (t *localToolSet) applicationTools(ctx context.Context) []mcptools.Tool {
	h := t.publications
	if h == nil || t.run == nil {
		return nil
	}
	tools := []mcptools.Tool{stationOverviewTool(), localFollowupTool()}
	var observe, publish, interact, live bool
	for _, app := range h.applications.Applications() {
		if !t.allowsApplication(app.ID) {
			continue
		}
		entry, ok := h.applications.Lookup(app.ID)
		if !ok {
			continue
		}
		_, direct := entry.Provider.(apphost.PublicationProvider)
		_, workflow := entry.Provider.(apphost.CheckpointedPublicationProvider)
		_, actions := entry.Provider.(apphost.InteractionProvider)
		_, broadcast := entry.Provider.(apphost.LiveProvider)
		publish = publish || direct || workflow
		interact = interact || actions
		live = live || broadcast
		if t.observations != nil && !observe {
			observe = len(t.observations.DiscoverApplication(ctx, app.ID)) > 0
		}
		if app.ID == "douyin" && h.home != nil && h.home.douyinWeb != nil && t.access != nil {
			// Status is available before the owner grants access to notices.
			tools = append(tools, localInboxTool())
			if t.douyinMemoryRequested && t.run.Tracked {
				record, _, err := h.home.douyinWeb.noticeState(t.access.fishID)
				if err == nil && record.NoticeAgent && record.NoticeAccount != "" {
					tools = append(tools, localDouyinRoundsTool(), localDouyinNoticeReplyTool())
				}
			}
		}
	}
	if observe {
		tools = append(tools, localAppObservationTool())
	}
	if publish && h.legacySubmission {
		tools = append(tools, localPublicationTool())
	} else if t.creatorApp == "" {
		tools = append(tools, localDraftTool())
	}
	if interact {
		tools = append(tools, localInteractionTool())
	}
	if live && t.creatorApp == "" {
		tools = append(tools, localLiveTool())
	}
	return tools
}

// Keep private drafts possible in an empty home, without advertising platform
// submission, connection IDs or platform options to the model.
func localDraftTool() mcptools.Tool {
	return mcptools.NewTool(localPublicationToolName, "仅管理本机私人草稿。draft 保存已登记成品，list 查询列表，status 或 cancel 使用原 job_id。没有可用的应用投稿入口。",
		`{"type":"object","properties":{"action":{"type":"string","enum":["draft","list","status","cancel"]},"title":{"type":"string"},"body":{"type":"string"},"project_artifact_id":{"type":"string"},"artifact_ids":{"type":"array","items":{"type":"string"}},"job_id":{"type":"string"},"after":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1}},"required":["action"],"additionalProperties":false}`)
}

// A mounted owner console may restore a detached registration. Merely having
// an editable checkout or a standalone CLI on disk never mounts that console.
func (h *localHomeService) workbenchMounted(app string) bool {
	switch app {
	case "bilibili":
		return h.biliWorkbench != nil
	case "douyin":
		return h.douyinWeb != nil
	case "wechat":
		return h.artifacts != nil && h.artifacts.chat != nil && h.artifacts.chat.wechat != nil
	}
	return false
}

func (h *LocalHomeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	app := strings.TrimPrefix(r.URL.Path, "/workbench/")
	if r.URL.Path == "/" {
		app = r.URL.Query().Get("workbench")
	}
	if isCreatorPersonaApp(app) && !h.home.workbenchMounted(app) {
		http.NotFound(w, r)
		return
	}
	h.Handler.ServeHTTP(w, r)
}

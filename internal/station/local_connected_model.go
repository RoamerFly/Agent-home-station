package station

import (
	"errors"
	"net/http"

	"wechat-bot/internal/websession"
)

// Model metadata and balance are owner operations. Recheck the original
// browser session, local identity, app switch and model revision on return.
func (h *localChatService) modelQueryGuard(owner *websession.Store, r *http.Request) func(LocalModelSettings) bool {
	initial, err := h.home.applicationOwner()
	app := r.PathValue("app")
	if err != nil || app != "" && (!isCreatorPersonaApp(app) || !h.applicationEnabled(app)) {
		return nil
	}
	return func(settings LocalModelSettings) bool {
		if _, _, ok := owner.Lookup(r); !ok {
			return false
		}
		latest, err := h.home.applicationOwner()
		return err == nil && latest == initial && (app == "" || h.applicationEnabled(app)) && h.models.modelGuard(settings, false)(r.Context()) == nil
	}
}

func (h *localChatService) modelChoices(owner *websession.Store) http.HandlerFunc {
	return owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		current := h.modelQueryGuard(owner, r)
		settings, err := h.models.View()
		if err != nil || current == nil {
			websession.Fail(w, 409, "本机主人或模型配置不可读")
			return
		}
		models, lookupErr := h.models.catalogue(r.Context(), func(view LocalModelSettings) bool { return view.Revision == settings.Revision && current(view) })
		if errors.Is(lookupErr, errModelScopeChanged) || !current(settings) {
			websession.Fail(w, 409, "模型设置或登录已变化，请刷新后重试")
			return
		}
		out := map[string]any{"models": models, "configured_model": settings.Model}
		if lookupErr != nil {
			out["warning"] = "在线模型目录暂不可用，已提供可选模型"
		}
		websession.Respond(w, 200, out)
	})
}

// The owner can still edit the app role while the app is paused. Never
// serialize the station settings (including legacy persona and endpoint).
func (h *localChatService) applicationModelView(owner *websession.Store) http.HandlerFunc {
	return owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		app := r.PathValue("app")
		if _, ok := h.applications.Lookup(app); !ok || !isCreatorPersonaApp(app) {
			websession.Fail(w, 404, "未找到此工作台")
			return
		}
		initial, err := h.home.applicationOwner()
		if err != nil {
			websession.Fail(w, 409, "本机主人身份不可用")
			return
		}
		store := localAppPersonaStore{dir: h.home.dataDir}
		profile, err := store.View(app)
		if err != nil {
			websession.Fail(w, 409, "应用角色暂不可读")
			return
		}
		out := map[string]any{"profile": profile, "source": "workstation"}
		if current := h.modelQueryGuard(owner, r); current != nil {
			if settings, err := h.models.View(); err == nil {
				out["model"] = settings.Model
				out["key_configured"] = settings.KeyConfigured
				out["revision"] = settings.Revision
				if profile.IncludeWorkstation {
					content, _, err := readSharedPersonaDocument(h.models.personaPath)
					if err == nil {
						out["workstation_persona"] = content
					} else {
						out["persona_unavailable"] = true
					}
				}
				if !current(settings) {
					websession.Fail(w, 409, "模型设置或应用状态已变化，请刷新后重试")
					return
				}
			}
		}
		latest, err := h.home.applicationOwner()
		saved, readErr := store.View(app)
		if _, _, ok := owner.Lookup(r); !ok || err != nil || latest != initial || readErr != nil || saved != profile {
			websession.Fail(w, 409, "登录或角色设置已变化，请刷新后重试")
			return
		}
		websession.Respond(w, 200, out)
	})
}

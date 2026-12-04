package station

import (
	"errors"
	"net/http"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	"wechat-bot/internal/websession"
)

var errBiliAppPaused = errors.New("哔哩哔哩已暂停，请在工作站应用中心启用")

func (b *biliWorkbench) powerState() string {
	switch err := b.powerCheck(); {
	case err == nil:
		return "on"
	case errors.Is(err, errBiliAppPaused):
		return "off"
	default:
		return "unavailable"
	}
}

func (b *biliWorkbench) powerCheck() error {
	if b.app == nil {
		return nil
	}
	state, err := b.app.Power()
	if err != nil {
		return errors.New("哔哩哔哩应用开关暂不可读")
	}
	if !state.Enabled {
		return errBiliAppPaused
	}
	return nil
}

func (b *biliWorkbench) powerRoutes(owner *websession.Store, mux *http.ServeMux, home *localHomeService) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, err := home.applicationOwner(); err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		var state biliapp.PowerState
		var err error
		if r.Method == http.MethodGet {
			state, err = b.app.Power()
		} else {
			var in struct {
				Enabled  *bool   `json:"enabled"`
				Revision *uint64 `json:"revision"`
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1024)
			if !websession.Decode(w, r, &in) {
				return
			}
			if in.Enabled == nil || in.Revision == nil {
				websession.Fail(w, http.StatusBadRequest, "请提交哔哩哔哩开关和当前版本")
				return
			}
			state, err = b.app.SetPower(*in.Revision, *in.Enabled)
			if err == nil && state.Enabled && home.artifacts != nil && home.artifacts.chat.creator != nil {
				home.artifacts.chat.creator.requestWake("bilibili")
			}
		}
		switch {
		case errors.Is(err, biliapp.ErrConflict):
			websession.Fail(w, http.StatusConflict, "哔哩哔哩应用开关已变化，请刷新")
		case err != nil:
			websession.Fail(w, http.StatusServiceUnavailable, "哔哩哔哩应用开关暂不可用")
		default:
			websession.Respond(w, http.StatusOK, struct {
				biliapp.PowerState
				LoginSaved bool `json:"login_saved"`
			}{state, b.cookie() != ""})
		}
	})
	const path = "/api/local/apps/bilibili/power"
	mux.HandleFunc("GET "+path, handle)
	mux.HandleFunc("POST "+path, handle)
}

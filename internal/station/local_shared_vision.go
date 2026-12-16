package station

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/websession"
)

// Application hosts call this after checking the source and conversation.
// The provider key remains inside the workbench's media tool host.
func (s *localProjectTools) sharedVisionObserve(owner *websession.Store, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, _, valid := owner.Lookup(r)
	r.Body = http.MaxBytesReader(w, r.Body, 29<<20)
	var in struct {
		Source  string           `json:"source"`
		Binding string           `json:"binding"`
		Prompt  string           `json:"prompt"`
		Images  []deepseek.Image `json:"images"`
		Tokens  int              `json:"tokens"`
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		websession.Fail(w, 415, "请求需要使用 JSON")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || strictjson.DecodeKnownFields(body, &in) != nil {
		websession.Fail(w, 400, "视觉请求格式无效或过大")
		return
	}
	if !strings.HasPrefix(in.Source, "wechat:") || strings.TrimSpace(strings.TrimPrefix(in.Source, "wechat:")) == "" || in.Binding == "" {
		websession.Fail(w, 409, "请重新获取工作站视觉授权后再试。")
		return
	}
	origin := func() error {
		current, _, ok := owner.Lookup(r)
		if !valid || !ok || current != session {
			return errors.New("vision_session_changed")
		}
		version, err := s.home.localStationVisionVersion(r.Context())
		if err != nil || version != in.Binding {
			return errors.New("vision_binding_changed")
		}
		return r.Context().Err()
	}
	text, err := s.home.observeLocalStationImages(r.Context(), in.Source, in.Prompt, in.Images, in.Tokens, origin)
	if err != nil || origin() != nil {
		websession.Fail(w, 409, "工作站视觉服务未返回有效结果，请检查公共媒体识别配置。")
		return
	}
	websession.Respond(w, 200, map[string]string{"text": text, "binding": in.Binding})
}

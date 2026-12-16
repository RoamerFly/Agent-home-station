package admin

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// This is a local, authenticated user action. It does not grant the model
// permission to read the file or require a running model.
func (s *Server) downloadStationAttachment(w http.ResponseWriter, r *http.Request) {
	m := s.manager
	ctx := r.Context()
	view := m.roleMemory(ctx)
	if !view.linked || view.token == "" {
		fail(w, 409, "请重新打开工作站来源的会话")
		return
	}
	sc, err := m.roleScope(ctx, r.PathValue("scope"))
	if err != nil {
		fail(w, 404, "会话不存在")
		return
	}
	var in struct {
		Revision int  `json:"expected_revision"`
		Index    *int `json:"media_index"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Index == nil || *in.Index < 0 || in.Revision <= 0 {
		fail(w, 400, "请选择消息版本和附件")
		return
	}
	check := func(ctx context.Context) error {
		if m.desktopRoundScope() != view.token || m.connectionPaused() || m.native.Account() != sc.Account {
			return errOriginal
		}
		client, ok := m.native.(executionIdentity)
		if !ok {
			return errOriginal
		}
		binding, e := m.readWechatBinding()
		if e != nil || binding.Digest == "" {
			return errOriginal
		}
		live, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		login, e := client.ExecutionScope(live)
		if e != nil || login == "" || binding.Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(login))) {
			return errOriginal
		}
		return ctx.Err()
	}
	o := stationOriginal{m: m, store: view.store, thread: sc.Thread, event: r.PathValue("id"), scope: view.token, revision: in.Revision, index: *in.Index, authorize: check}
	started := false
	err = o.withOriginal(ctx, func(f *os.File, info originalInfo) error {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.filename}))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Wechat-Filename", url.PathEscape(info.filename))
		h.Set("X-Wechat-Variant", info.media.Variant)
		h.Set("X-Wechat-SHA256", info.media.SHA256)
		h.Set("Content-Length", strconv.FormatInt(info.media.Bytes, 10))
		started = true
		_, e := io.Copy(w, f)
		return e
	})
	if err != nil && !started {
		fail(w, 409, err.Error())
	}
}

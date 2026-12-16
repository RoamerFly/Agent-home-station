package station

import (
	"context"
	"crypto/sha256"
	"fmt"

	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/workbenchlink"
)

// Keep model paths, the owner's resource registration and service credentials
// inside the station. The application only gets a lease-scoped change token.
func stationAudioPage(ctx context.Context, asr stationLocalASR, guard func(context.Context) error, salt string, req workbenchlink.Request, reply workbenchlink.Reply) workbenchlink.Reply {
	version, err := asr.ready(ctx)
	if err != nil {
		return workbenchlink.Reply{Error: "请在工作站的项目工具中启用本机语音识别并登记可用模型"}
	}
	reply.AudioVersion = fmt.Sprintf("%x", sha256.Sum256([]byte(salt+version)))
	changed := workbenchlink.Reply{Error: "本机语音识别授权或资源已变更，请重新确认"}
	check := func() error {
		if e := guard(ctx); e != nil {
			return e
		}
		now, e := asr.ready(ctx)
		if e != nil || now != version {
			return errModelScopeChanged
		}
		return ctx.Err()
	}
	if req.Operation == "work-audio-context" && len(req.Audio) == 0 && check() == nil {
		return reply
	}
	if req.Operation != "work-audio" || req.AudioVersion != reply.AudioVersion || len(req.Audio) > 1<<20 {
		return changed
	}
	rate, duration, err := mediaspec.PCM16WAVInfo(req.Audio)
	if err != nil || rate != 16000 || duration > 30.001 || check() != nil {
		return changed
	}
	text, err := asr.transcribe(ctx, req.Audio, check)
	if check() != nil {
		return changed
	}
	if mediaspec.IsNoSpeech(err) {
		reply.NoSpeech = true
		return reply
	}
	if err != nil || text == "" {
		return workbenchlink.Reply{Error: "工作站本机转写失败，请检查语音模型"}
	}
	reply.Text = text
	return reply
}

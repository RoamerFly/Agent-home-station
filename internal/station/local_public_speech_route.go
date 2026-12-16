package station

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"wechat-bot/internal/websession"
)

const sharedSpeechRoute = "/api/local/project-tools/station-speech/synthesize"

// The legacy WeChat application uses the same workstation speech operation as
// local chat. The application keeps its own source, task and delivery records.
func (s *localProjectTools) sharedSpeech(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	stamp, err := s.publicAudioStamp(ctx, localTTSPackage)
	if err != nil {
		websession.Fail(w, http.StatusForbidden, "本机语音授权或登记不可用")
		return
	}
	current := func() bool { now, err := s.publicAudioStamp(ctx, localTTSPackage); return err == nil && now == stamp }
	record, err := s.home.identity.Read()
	if err != nil || record.LocalOwner == nil {
		websession.Fail(w, http.StatusConflict, "本机主人身份不可用")
		return
	}
	if r.Method == http.MethodGet {
		host, err := s.forFish(record.FishID)
		if err == nil {
			_, err = installedLocalProject(ctx, host, localProjectOperation{pkg: localTTSPackage, capability: localTTSCapability})
		}
		if err != nil || s.tts == nil {
			websession.Fail(w, http.StatusServiceUnavailable, "本机语音工具未启用")
			return
		}
		info, err := s.tts.Info(ctx, record.FishID)
		if err != nil || info.Binding == "" || len(info.Voices) == 0 || !current() {
			websession.Fail(w, http.StatusServiceUnavailable, "没有可用的已登记声线")
			return
		}
		websession.Respond(w, http.StatusOK, map[string]any{"authorization": stamp, "voices": info.Voices, "default_voice_id": info.DefaultVoiceID})
		return
	}
	var request struct {
		localTTSRequest
		Authorization string `json:"authorization"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 80<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		websession.Fail(w, http.StatusBadRequest, "语音合成参数无效")
		return
	}
	if request.Authorization != stamp || !current() {
		websession.Fail(w, http.StatusConflict, "语音授权已变化，请重新获取声线目录")
		return
	}
	result, err := s.synthesizePublicSpeech(ctx, record.FishID, request.localTTSRequest)
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "工作站语音合成未完成")
		return
	}
	if !current() {
		websession.Fail(w, http.StatusConflict, "语音合成期间授权或登记已变化")
		return
	}
	websession.Respond(w, http.StatusOK, map[string]any{
		"authorization": stamp, "voice_id": result.VoiceID, "voice_version": result.Version,
		"speed": result.Speed, "wav_base64": base64.StdEncoding.EncodeToString(result.WAV),
	})
}

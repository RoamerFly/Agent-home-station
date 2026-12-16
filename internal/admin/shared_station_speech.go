package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const stationSpeechRoute = "/api/local/project-tools/station-speech/synthesize"

type stationSpeechVoice struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Version  string  `json:"version"`
	SpeedMin float64 `json:"speed_min"`
	SpeedMax float64 `json:"speed_max"`
}

type stationSpeechCatalog struct {
	stamp, scope   string
	Voices         []stationSpeechVoice `json:"voices"`
	DefaultVoiceID string               `json:"default_voice_id"`
}

// The localhost session identifies the workstation, not the originating
// WeChat task. Bind a directory to one authorized application request.
func (p *permittedTools) stationSpeechScope() string {
	in := p.trace
	if in.TraceID == "" || !p.privileged() || !p.manager.agentTaskActive(in) {
		return ""
	}
	if in.TaskID != "" {
		task, ok := p.manager.agent.lookupTask(in.TaskID, in.Account, in.Thread)
		if !ok || task.Sender != in.Sender || taskSourceThread(task) != in.Thread {
			return ""
		}
	}
	return agentID("station-speech-v1", in.Account, in.Thread, in.Sender, in.TraceID, in.TaskID)
}

func (p *permittedTools) stationSpeechCatalog(ctx context.Context) (stationSpeechCatalog, error) {
	var catalog stationSpeechCatalog
	scope := p.stationSpeechScope()
	if scope == "" {
		return catalog, errors.New("当前请求不是已核对的管理员会话")
	}
	session, err := p.stationToolLogin(ctx)
	if err != nil {
		return catalog, err
	}
	return p.readStationSpeechCatalog(ctx, session, scope)
}

func (p *permittedTools) readStationSpeechCatalog(ctx context.Context, session stationToolSession, scope string) (stationSpeechCatalog, error) {
	var response struct {
		stationSpeechCatalog
		Authorization string `json:"authorization"`
	}
	if scope == "" || scope != p.stationSpeechScope() {
		return stationSpeechCatalog{}, errors.New("语音会话授权已变化")
	}
	data, err := p.stationToolRequest(ctx, session, http.MethodGet, stationSpeechRoute, nil)
	if err != nil || json.Unmarshal(data, &response) != nil || len(response.Voices) == 0 || len(response.Authorization) != 64 || scope != p.stationSpeechScope() {
		return stationSpeechCatalog{}, errors.New("工作站语音声线暂不可读")
	}
	response.stamp, response.scope = response.Authorization, scope
	return response.stationSpeechCatalog, nil
}

func (c stationSpeechCatalog) voice(id string) (stationSpeechVoice, bool) {
	if id == "" {
		id = c.DefaultVoiceID
	}
	for _, voice := range c.Voices {
		if voice.ID == id && voice.Version != "" {
			return voice, true
		}
	}
	return stationSpeechVoice{}, false
}

func (p *permittedTools) synthesizeStationSpeech(ctx context.Context, raw json.RawMessage, catalog stationSpeechCatalog) (string, error) {
	if catalog.scope == "" || catalog.scope != p.stationSpeechScope() || catalog.stamp == "" || !p.manager.Config().Companion.Permissions.SendVoice {
		return "", errors.New("当前微信会话未获语音授权")
	}
	var request struct {
		Authorization string   `json:"authorization"`
		VoiceID       string   `json:"voice_id"`
		Text          string   `json:"text"`
		Speed         *float64 `json:"speed"`
		Language      string   `json:"text_language"`
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &request) != nil || strings.TrimSpace(request.Text) == "" || len(request.Text) > 12000 {
		return "", toolInputError("station_speech_arguments_invalid")
	}
	for key := range fields {
		if key != "voice_id" && key != "text" && key != "speed" && key != "text_language" {
			return "", toolInputError("station_speech_unsupported_argument: " + key)
		}
	}
	voice, ok := catalog.voice(request.VoiceID)
	if !ok {
		return "", toolInputError("station_speech_voice_not_registered")
	}
	if request.Speed == nil {
		normal := 1.0
		request.Speed = &normal
	}
	if *request.Speed < voice.SpeedMin || *request.Speed > voice.SpeedMax {
		return "", toolInputError("station_speech_speed_out_of_range")
	}
	request.VoiceID, request.Authorization = voice.ID, catalog.stamp
	session, err := p.stationToolLogin(ctx)
	if err != nil {
		return "", err
	}
	if catalog.scope != p.stationSpeechScope() || !p.manager.Config().Companion.Permissions.SendVoice {
		return "", errors.New("合成前语音授权已变化")
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	data, err := p.stationToolRequest(bounded, session, http.MethodPost, stationSpeechRoute, request)
	if err != nil {
		return "", err
	}
	var result struct {
		Authorization string `json:"authorization"`
		VoiceID       string `json:"voice_id"`
		Version       string `json:"voice_version"`
		Audio         string `json:"wav_base64"`
	}
	if json.Unmarshal(data, &result) != nil || result.Authorization != catalog.stamp || result.VoiceID != voice.ID || result.Version != voice.Version || len(result.Audio) > 44<<20 {
		return "", errors.New("工作站语音结果与所选声线不一致")
	}
	wav, err := base64.StdEncoding.DecodeString(result.Audio)
	if err != nil || len(wav) == 0 || len(wav) > 32<<20 {
		return "", errors.New("工作站语音音频无效")
	}
	guard := func(bound context.Context) error {
		if err := checkOutputAuthority(ctx); err != nil {
			return err
		}
		if !p.manager.Config().Companion.Permissions.SendVoice {
			return errors.New("语音权限已关闭")
		}
		current, err := p.readStationSpeechCatalog(bound, session, catalog.scope)
		if err != nil {
			return err
		}
		if now, ok := current.voice(voice.ID); !ok || now.Version != voice.Version || current.stamp != catalog.stamp {
			return errors.New("语音授权或声线在合成期间已变更")
		}
		return nil
	}
	if err := guard(ctx); err != nil {
		return "", err
	}
	output, err := preparePublicAudioPreview(ctx, p.manager.dir, wav, 0)
	if err != nil {
		return "", err
	}
	staged, err := p.stageOutputWithAsset(withOutputAuthority(ctx, guard), output, &assetOriginal{VoiceID: voice.ID, VoiceEngine: "GPT-SoVITS", SynthesisText: request.Text, SynthesisTextKnown: true, VoiceComplete: true, Data: wav, MIME: "audio/wav", Filename: voice.Label + "-语音.wav"})
	if err != nil {
		return "", err
	}
	var value map[string]any
	if json.Unmarshal([]byte(staged), &value) != nil {
		return "", errors.New("工作站语音成品记录无效")
	}
	value["voice_id"], value["voice_name"], value["voice_resource_version"] = voice.ID, voice.Label, voice.Version
	value["engine"], value["synthesized"], value["wechat_sends"] = "GPT-SoVITS", true, 0
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

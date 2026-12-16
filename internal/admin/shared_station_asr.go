package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/mediatranscribe"
	"wechat-bot/internal/pluginhost"
)

const stationASRPath = "/api/local/project-tools/audio-cpp/transcribe"

type stationASR struct {
	host    *permittedTools
	session stationToolSession
	version string
}

func (m *Manager) readyStationASR(ctx context.Context) *stationASR {
	host := &permittedTools{manager: m}
	if info, err := os.Stat(host.stationToolPasswordPath()); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	session, err := host.stationToolLogin(ctx)
	if err != nil {
		return nil
	}
	station := &stationASR{host: host, session: session}
	station.version = station.currentVersion(ctx)
	if station.version == "" {
		return nil
	}
	return station
}

func (station *stationASR) currentVersion(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	host, session := station.host, station.session
	if session.BaseURL != host.stationToolBaseURL() {
		return ""
	}
	if info, err := os.Stat(host.stationToolPasswordPath()); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := host.stationToolRequest(ctx, session, http.MethodGet, stationASRPath, nil)
	var view struct {
		Ready   bool   `json:"ready"`
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(data, &view) != nil || !view.Ready || view.Version == "" {
		return ""
	}
	return view.Version
}

// The same authorization applies to a fresh transcript and to a cache hit.
// A cached text is reusable only under the selected transcription version.
type receivedVoiceAccess struct {
	station *stationASR
	scope   string
	check   func(context.Context) error
}

func (access receivedVoiceAccess) verifyResult(ctx context.Context) error {
	if access.station != nil && access.station.currentVersion(ctx) != access.station.version {
		return errors.New("media_station_asr_changed")
	}
	return access.check(ctx)
}

func (m *Manager) receivedVoiceAccess(ctx context.Context, message linuxnative.Message) (receivedVoiceAccess, error) {
	var denied receivedVoiceAccess
	installed, err := m.installedServiceState(ctx, mediatranscribe.PluginID, "media")
	if err != nil {
		return denied, err
	}
	if !installed {
		return denied, toolInputError("media_transcription_plugin_migration_required")
	}
	station := m.readyStationASR(ctx)
	if station == nil && !m.mediaTranscriptionConfigured(ctx) {
		return denied, toolInputError("media_transcription_configuration_required")
	}
	base, err := m.newReceivedSharePolicyFor(ctx, message, mediatranscribe.CapabilityID)
	if err != nil {
		return denied, err
	}
	item, err := base.store.Installed(ctx, mediatranscribe.PluginID)
	if err != nil {
		return denied, err
	}
	cfg, err := base.store.Configuration(ctx, mediatranscribe.PluginID)
	if err != nil {
		return denied, err
	}
	job := pluginhost.Job{Plugin: mediatranscribe.PluginID, Tool: mediatranscribe.CapabilityID, Context: base.invocation(), Version: item.Package.Version, PackageDigest: item.Digest, ConfigRevision: strconv.Itoa(cfg.Revision)}
	version := "plugin"
	if station != nil {
		version = station.version
	}
	check := func(ctx context.Context) error {
		if err := base.Check(ctx, job, pluginhost.Capability{}); err != nil {
			return err
		}
		current, err := base.store.Installed(ctx, job.Plugin)
		if err != nil || current.Revision != item.Revision {
			return errors.New("media_transcription_authority_changed")
		}
		if station != nil {
			if station.session.BaseURL != station.host.stationToolBaseURL() {
				return errors.New("media_station_asr_changed")
			}
			return nil
		}
		if !m.mediaTranscriptionConfigured(ctx) {
			return errors.New("media_transcription_configuration_changed")
		}
		return nil
	}
	scope := agentID("received-voice", job.Context.Account, item.Digest, strconv.Itoa(item.Revision), job.ConfigRevision, version)
	return receivedVoiceAccess{station: station, scope: scope, check: check}, check(ctx)
}

func (m *Manager) transcribeNativeAudio(ctx context.Context, message linuxnative.Message, data []byte, access receivedVoiceAccess) (string, error) {
	if err := access.check(ctx); err != nil {
		return "", err
	}
	station := access.station
	wav, err := normalizeSpeech(ctx, m.dir, data)
	if err != nil {
		return "", err
	}
	if err = access.check(ctx); err != nil {
		return "", err
	}
	var text string
	if station != nil {
		text, err = station.transcribe(ctx, wav, access.check)
	} else {
		policy, e := m.newMediaTranscriptionPolicy(ctx, message, wav)
		if e != nil {
			return "", e
		}
		origin := policy.originCheck
		policy.originCheck = func(ctx context.Context, j pluginhost.Job, c pluginhost.Capability) error {
			if err := access.check(ctx); err != nil {
				return err
			}
			return origin(ctx, j, c)
		}
		text, err = policy.transcribe(ctx)
	}
	if changed := access.verifyResult(ctx); changed != nil {
		return "", changed
	}
	return text, err
}

func (station *stationASR) transcribe(ctx context.Context, wav []byte, check func(context.Context) error) (string, error) {
	if err := check(ctx); err != nil {
		return "", err
	}
	data, err := station.host.stationToolRequest(ctx, station.session, http.MethodPost, stationASRPath, map[string]any{"version": station.version, "audio": wav})
	if err != nil {
		return "", toolInputError("公共语音转写未返回结果，请用station_tool_manage 的 status 核对 audio-cpp；本次未切换到云端")
	}
	if err := check(ctx); err != nil {
		return "", err
	}
	var result struct {
		Status string `json:"status"`
		Text   string `json:"text"`
	}
	if json.Unmarshal(data, &result) != nil {
		return "", toolInputError("公共语音转写响应格式无效")
	}
	if result.Status == "no_recognizable_speech" {
		return "", &mediaspec.Failure{Code: "ASR_RESPONSE_HAVE_NO_WORDS"}
	}
	if result.Status != "transcribed" || strings.TrimSpace(result.Text) == "" {
		return "", toolInputError("公共语音转写未返回有效文字")
	}
	return result.Text, nil
}

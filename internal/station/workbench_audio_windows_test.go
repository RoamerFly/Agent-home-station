package station

import (
	"context"
	"testing"

	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/workbenchlink"
)

func TestWorkbenchAudioPage(t *testing.T) {
	ctx := t.Context()
	version := "local-resource"
	calls := 0
	asr := stationLocalASR{
		version: func(context.Context) (string, error) { return version, nil },
		transcribe: func(context.Context, []byte, func() error) (string, error) {
			calls++
			if calls == 1 {
				return "", &mediaspec.Failure{Code: "ASR_RESPONSE_HAVE_NO_WORDS"}
			}
			version = "changed"
			return "late result", nil
		},
	}
	run := func(salt string, req workbenchlink.Request) workbenchlink.Reply {
		return stationAudioPage(ctx, asr, func(context.Context) error { return ctx.Err() }, salt, req, workbenchlink.Reply{})
	}
	info := run("lease", workbenchlink.Request{Operation: "work-audio-context"})
	if info.Error != "" || info.AudioVersion == "" || info.AudioVersion == version {
		t.Fatal("invalid audio context")
	}
	req := workbenchlink.Request{Operation: "work-audio", AudioVersion: info.AudioVersion}
	for _, wav := range [][]byte{nil, []byte("invalid"), syntheticMonoWAV(t, 8000, 8000), syntheticMonoWAV(t, 16000, 31*16000)} {
		req.Audio = wav
		if run("lease", req).Error == "" {
			t.Fatal("accepted an invalid audio page")
		}
	}
	req.Audio = syntheticMonoWAV(t, 16000, 30*16000)
	if run("new-lease", req).Error == "" || calls != 0 {
		t.Fatal("stale audio binding used")
	}
	if res := run("lease", req); !res.NoSpeech || res.Error != "" || res.Text != "" {
		t.Fatal("no speech lost")
	}
	if res := run("lease", req); res.Error == "" || res.Text != "" {
		t.Fatal("returned result after the resource changed")
	}
	if run("lease", req).Error == "" || calls != 2 {
		t.Fatal("accepted changed resource")
	}
}

// Package mediatest supplies isolated local endpoints and generated fixtures.
package mediatest

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type Fixture struct {
	Project, Config, Key       string
	Images, Audio, Transcripts atomic.Int32
}

func Start(t *testing.T) *Fixture {
	t.Helper()
	f := &Fixture{Project: t.TempDir(), Config: filepath.Join(t.TempDir(), "模型服务.json"), Key: rand.Text()}
	var pic bytes.Buffer
	if e := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 16, 16))); e != nil {
		t.Fatal(e)
	}
	wav := make([]byte, 44+3200)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	copy(wav[36:], "data")
	for i, n := range map[int]uint32{4: 3236, 16: 16, 20: 65537, 24: 16000, 28: 32000, 32: 1048578, 40: 3200} {
		binary.LittleEndian.PutUint32(wav[i:], n)
	}
	for name, b := range map[string][]byte{"封面.png": pic.Bytes(), "图二.png": pic.Bytes(), "旁白.wav": wav} {
		if e := os.WriteFile(filepath.Join(f.Project, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+f.Key+r.URL.Path || strings.Contains(body, f.Key) || strings.Contains(body, "封面.png") || strings.Contains(body, "旁白.wav") {
			t.Error("unexpected credential or local metadata")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/image":
			f.Images.Add(1)
			if strings.Count(body, base64.StdEncoding.EncodeToString(pic.Bytes())) != 2 || !strings.Contains(body, "比较画面") {
				t.Error("expected both snapshots and prompt")
			}
			io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":"图片样例"}}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`)
		case "/audio":
			f.Audio.Add(1)
			if !strings.Contains(body, base64.StdEncoding.EncodeToString(wav)) {
				t.Error("missing WAV")
			}
			io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"听辨样例"}}]}`)
		case "/transcribe":
			f.Transcripts.Add(1)
			if !bytes.Contains(b, wav) || !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				t.Error("missing multipart WAV")
			}
			io.WriteString(w, `{"text":"转写样例"}`)
		default:
			t.Error("unexpected route")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	cfg := map[string]any{"asr_format": "multipart"}
	for mode, route := range map[string]string{"image": "vision", "audio": "audio_review", "transcribe": "asr"} {
		cfg[route+"_endpoint"] = server.URL + "/" + mode
		cfg[route+"_key"] = f.Key + "/" + mode
		cfg[route+"_model"] = "fixture-" + mode
	}
	b, _ := json.Marshal(cfg)
	if e := os.WriteFile(f.Config, b, 0600); e != nil {
		t.Fatal(e)
	}
	return f
}

const Images = `{"mode":"image","files":[{"path":"封面.png"},{"path":"图二.png"}],"prompt":"比较画面","thinking":false,"max_tokens":1200,"timeout_seconds":19}`
const Audio = `{"mode":"audio","files":[{"path":"旁白.wav"}],"prompt":"听辨语气"}`
const Transcribe = `{"mode":"transcribe","files":[{"path":"旁白.wav"}]}`

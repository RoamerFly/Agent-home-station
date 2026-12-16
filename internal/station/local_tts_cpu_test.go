package station

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalTTSCPURouting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gpt_sovits.py")
	reg := localTTSRegistration{Runner: path, Device: "cuda"}
	if err := os.WriteFile(path, []byte("old runner"), 0600); err != nil {
		t.Fatal(err)
	}
	if useSpeechCPU(reg, "早上好") {
		t.Fatal("legacy runner cannot accept a session")
	}
	if err := os.WriteFile(path, []byte("'--station-cpu-session-v1'"), 0600); err != nil {
		t.Fatal(err)
	}
	if !useSpeechCPU(reg, strings.Repeat("字", 120)) || useSpeechCPU(reg, strings.Repeat("字", 121)) {
		t.Fatal("unexpected short-speech routing")
	}
}

func TestLocalTTSCPULifetimeAndCancellation(t *testing.T) {
	now := time.Now()
	wctx, stop := context.WithCancel(context.Background())
	w := &speechCPUWorker{key: "scope/voice", work: t.TempDir(), cancel: stop, done: make(chan struct{}), started: now}
	if !w.reusable(w.key, now) || w.reusable("another", now) || w.reusable(w.key, now.Add(4*time.Minute)) {
		t.Fatal("unexpected session reuse")
	}
	s := &localTTSService{cpu: w, runGate: make(chan struct{}, 1)}
	go func() { <-wctx.Done(); close(w.done) }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.runSpeechCPU(ctx, "owner", "binding", localTTSRegistration{}, localTTSVoiceRegistration{}, "hello", "en", 1)
	if !errors.Is(err, context.Canceled) || s.cpu != nil || w.reusable(w.key, now) {
		t.Fatal("cancelled session retained", err)
	}
}

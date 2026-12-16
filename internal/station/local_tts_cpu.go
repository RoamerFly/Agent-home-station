package station

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/agenthost"
)

// No sockets or additional privileges. Only requests to the same owner,
// registration, language and voice may share a CPU model. The broker's
// five-minute process lifetime remains an independent hard ceiling.
const speechCPUIdle = 2 * time.Minute

type speechCPUWorker struct {
	key, work string
	cancel    context.CancelFunc
	done      chan struct{}
	started   time.Time
	idle      *time.Timer
}

func useSpeechCPU(reg localTTSRegistration, text string) bool {
	if filepath.Base(reg.Runner) != "gpt_sovits.py" || utf8.RuneCountInString(text) > 120 {
		return false
	}
	data, err := localTTSReadRegular(reg.Runner, 1<<20)
	return err == nil && bytes.Contains(data, []byte("'--station-cpu-session-v1'"))
}

func (w *speechCPUWorker) reusable(key string, now time.Time) bool {
	if w == nil || key != w.key || now.Sub(w.started) > 3*time.Minute {
		return false
	}
	select {
	case <-w.done:
		return false
	default:
		return true
	}
}

// The caller owns runGate, including during receipt verification.
func (s *localTTSService) stopSpeechCPU() {
	if w := s.cpu; w != nil {
		s.cpu = nil
		if w.idle != nil {
			w.idle.Stop()
		}
		w.cancel()
		<-w.done
	}
}

func (s *localTTSService) startSpeechCPU(key, work string, config agenthost.Config, argv []string, env map[string]string) {
	parent := s.lifetime
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, localTTSDefaultTimeout)
	w := &speechCPUWorker{key: key, work: work, started: time.Now(), cancel: cancel, done: make(chan struct{})}
	s.cpu = w
	go func() {
		defer close(w.done)
		defer cancel()
		defer os.RemoveAll(config.Windows.Spool)
		defer os.RemoveAll(work)
		_, _, _ = agenthost.RunSpeechIsolated(ctx, config, work, append(argv, "--station-cpu-session-v1"), env)
	}()
}

func (s *localTTSService) runSpeechCPU(ctx context.Context, fish, binding string, reg localTTSRegistration, voice localTTSVoiceRegistration, text, language string, speed float64) (result localTTSResult, err error) {
	w := s.cpu
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	defer func() {
		if err != nil {
			s.stopSpeechCPU()
			return
		}
		var timer *time.Timer
		timer = time.AfterFunc(speechCPUIdle, func() {
			s.runGate <- struct{}{}
			defer func() { <-s.runGate }()
			if s.cpu == w && w.idle == timer {
				s.stopSpeechCPU()
			}
		})
		w.idle = timer
	}()
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return localTTSResult{}, err
	}
	id := hex.EncodeToString(nonce[:])
	job, _ := json.Marshal(map[string]any{"id": id, "text": text, "language": language, "speed": speed})
	root, err := os.OpenRoot(w.work)
	if err != nil {
		return localTTSResult{}, err
	}
	defer root.Close()
	f, err := root.OpenFile(id+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return localTTSResult{}, err
	}
	_, writeErr := f.Write(job)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return localTTSResult{}, err
	}
	if err = root.Rename(id+".part", "next.json"); err != nil {
		return localTTSResult{}, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return localTTSResult{}, ctx.Err()
		case <-w.done:
			return localTTSResult{}, errors.New("station_speech_cpu_worker_stopped")
		case <-ticker.C:
			if _, err := root.Lstat(id + ".done"); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return localTTSResult{}, err
			}
			defer root.Remove(id + ".done")
			defer root.Remove(id + ".wav")
			receipt, err := localTTSReadRegular(filepath.Join(w.work, id+".done"), localTTSOutputMaxBytes)
			if err != nil {
				return localTTSResult{}, err
			}
			return s.checkedSpeech(ctx, binding, reg, voice, text, speed, filepath.Join(w.work, id+".wav"), receipt)
		}
	}
}

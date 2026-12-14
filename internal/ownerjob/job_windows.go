// Package ownerjob coordinates local command-line jobs. It has no access to
// station task IDs, chat requests, or delivery capabilities.
package ownerjob

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"time"
	"wechat-bot/internal/hostfile"
)

type Status struct {
	ID    string `json:"job_id"`
	State string `json:"status"`
	SHA   string `json:"sha256,omitempty"`
}
type Job struct {
	dir     string
	release func()
}

func Start(root string) (*Job, Status, error) {
	var id [16]byte
	rand.Read(id[:])
	s := Status{ID: hex.EncodeToString(id[:]), State: "running"}
	j := &Job{dir: filepath.Join(root, s.ID)}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, s, err
	}
	if err := os.Mkdir(j.dir, 0700); err != nil {
		return nil, s, err
	}
	unlock, err := hostfile.TryLock(j.path("worker"))
	if err != nil {
		return nil, s, err
	}
	j.release = unlock
	if err = j.save(s); err != nil {
		unlock()
		return nil, s, err
	}
	return j, s, nil
}
func (j *Job) Close()                  { j.release() }
func (j *Job) path(file string) string { return filepath.Join(j.dir, file) }
func (j *Job) save(s Status) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(j.path("status.json"), b)
}
func (j *Job) load() (Status, error) {
	var s Status
	b, err := os.ReadFile(j.path("status.json"))
	if err != nil || json.Unmarshal(b, &s) != nil || s.ID != filepath.Base(j.dir) {
		return s, errors.New("无法读取本机任务")
	}
	return s, nil
}

func Control(root, id string, cancel bool) (Status, error) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 16 || id != hex.EncodeToString(b) {
		return Status{}, errors.New("任务编号无效")
	}
	j := &Job{dir: filepath.Join(root, id)}
	unlock, err := hostfile.Lock(j.path("decision"))
	if err != nil {
		return Status{}, errors.New("找不到本机任务")
	}
	defer unlock()
	s, err := j.load()
	if err != nil || s.State != "running" && s.State != "cancelling" {
		return s, err
	}
	// The OS releases this separate lease even on an abnormal process exit.
	release, err := hostfile.TryLock(j.path("worker"))
	if err == nil {
		release()
		s.State = "interrupted"
	} else if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return s, err
	} else if cancel {
		s.State = "cancelling"
	} else {
		return s, nil
	}
	return s, j.save(s)
}

// Watch cancels inference when a separate invocation requests cancellation.
func (j *Job) Watch(ctx context.Context, cancel context.CancelFunc) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			unlock, err := hostfile.Lock(j.path("decision"))
			if err != nil {
				cancel()
				return
			}
			s, err := j.load()
			unlock()
			if err != nil || s.State != "running" {
				cancel()
				return
			}
		}
	}
}

// Finish serializes cancellation with publication. No intermediate file
// becomes an owner's output until the worker wins this decision.
func (j *Job) Finish(sha string, publish func() error) (Status, error) {
	unlock, err := hostfile.Lock(j.path("decision"))
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	s, err := j.load()
	if err != nil {
		return s, err
	}
	switch s.State {
	case "cancelling":
		s.State = "cancelled"
	case "running":
		s.State = "failed"
		if publish != nil {
			if err = publish(); err == nil {
				s.State = "completed"
				s.SHA = sha
			}
		}
	default:
		return s, errors.New("任务已结束")
	}
	return s, errors.Join(err, j.save(s))
}

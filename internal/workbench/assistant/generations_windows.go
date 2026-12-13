package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"wechat-bot/internal/workbenchlink"
)

// This is a receipt for a generation, not conversation history. Keep only
// references and measured counts. Never add comment, role or answer text.
type generation struct {
	ID          string              `json:"id"`
	Application string              `json:"application"`
	Target      Target              `json:"target"`
	Source      string              `json:"source"`
	Model       string              `json:"model"`
	Revision    string              `json:"revision"`
	Inherit     bool                `json:"inherit"`
	Started     time.Time           `json:"started"`
	Ended       *time.Time          `json:"ended,omitempty"`
	State       string              `json:"state"`
	Meter       workbenchlink.Meter `json:"meter"`
}

func (t Target) digest() string {
	id := sha256.Sum256([]byte(t.Scope + "\x00" + t.Work + "\x00" + t.ID))
	return hex.EncodeToString(id[:])
}

func (s *Store) generations(change *generation) ([]generation, error) {
	items := []generation{}
	var apply func() error
	if change != nil {
		apply = func() error {
			if change.Ended == nil {
				items = append([]generation{*change}, items...)
				return nil
			}
			for i := range items {
				if items[i].ID == change.ID && items[i].Ended == nil {
					items[i] = *change
					return nil
				}
			}
			return errConflict
		}
	}
	err := s.record("generations.bin", &items, apply)
	return items, err
}

func (s *Store) history(w http.ResponseWriter, r *http.Request) {
	items, err := s.generations(nil)
	respond(w, items, err)
}

func (s *Store) generate(ctx context.Context, input generateRequest) (suggestion, error) {
	cfg, err := s.read()
	if err != nil {
		return suggestion{}, err
	}
	if cfg.Revision == "" || cfg.Revision != input.Revision {
		return suggestion{}, errChanged
	}
	task := generation{ID: rand.Text(), Application: s.app, Target: input.Target, Source: cfg.Source, Revision: cfg.Revision, Started: time.Now().UTC(), State: "started"}
	if cfg.Source == "independent" {
		task.Model = cfg.Model
	}
	if _, err := s.generations(&task); err != nil {
		return suggestion{}, err
	}
	result, err := s.compose(ctx, input, cfg, &task)
	end := time.Now().UTC()
	task.Ended = &end
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		task.State = "cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.State = "timeout"
	case errors.Is(err, errChanged):
		task.State = "changed"
	case errors.Is(err, workbenchlink.ErrOffline):
		task.State = "offline"
	case err != nil:
		task.State = "failed"
	default:
		task.State = "generated"
	}
	if _, saveErr := s.generations(&task); saveErr != nil {
		if err == nil {
			result.Notice = "建议已生成，但本机记录未能更新，请勿重复生成"
		}
	}
	return result, err
}

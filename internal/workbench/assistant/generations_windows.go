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
	ChatExternal bool                `json:"chat_external,omitempty"`
	ChatComfy    bool                `json:"chat_comfy,omitempty"`
	ChatPublic   bool                `json:"chat_public,omitempty"`
	ChatSession  string              `json:"chat_session,omitempty"`
	ChatCache    bool                `json:"chat_cache,omitempty"`
	ChatProject  bool                `json:"chat_project,omitempty"`
	Kind         string              `json:"kind,omitempty"`
	ID           string              `json:"id"`
	Application  string              `json:"application"`
	Target       Target              `json:"target"`
	Source       string              `json:"source"`
	Model        string              `json:"model"`
	Revision     string              `json:"revision"`
	Inherit      bool                `json:"inherit"`
	Started      time.Time           `json:"started"`
	Ended        *time.Time          `json:"ended,omitempty"`
	State        string              `json:"state"`
	Meter        workbenchlink.Meter `json:"meter"`
}

func (t Target) digest() string {
	scope := t.Scope
	if t.Account != "" {
		scope += ":" + t.Account
	}
	id := sha256.Sum256([]byte(scope + "\x00" + t.Work + "\x00" + t.ID))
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
	var filter struct {
		Account string `json:"account"`
	}
	if r.ContentLength != 0 && !readRequest(r, &filter) {
		http.Error(w, "账号格式无效", 400)
		return
	}
	items, err := s.generations(nil)
	if filter.Account != "" && !s.allowed(Target{Scope: "account", Account: filter.Account}) {
		respond(w, nil, errChanged)
		return
	}
	visible := items[:0]
	for _, item := range items {
		if item.Target.Account == filter.Account || item.Target.Account == "" && item.Target.Scope != "chat" {
			item.ChatSession, item.ChatCache = "", false
			visible = append(visible, item)
		}
	}
	respond(w, visible, err)
}

func (s *Store) generate(ctx context.Context, input generateRequest) (suggestion, error) {
	cfg, err := s.read()
	if err != nil {
		return suggestion{}, err
	}
	if cfg.Revision == "" || cfg.Revision != input.Revision || !s.allowed(input.Target) {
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
	if saveErr := s.finishGeneration(ctx, &task, err); saveErr != nil && err == nil {
		result.Notice = "建议已生成，但本机记录未能更新，请勿重复生成"
	}
	return result, err
}

func (s *Store) finishGeneration(ctx context.Context, task *generation, err error) error {
	end := time.Now().UTC()
	task.Ended = &end
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		task.State = "cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.State = "timeout"
	case errors.Is(err, errChanged) || errors.Is(err, errChatChanged) || errors.Is(err, errPictureStale):
		task.State = "changed"
	case errors.Is(err, workbenchlink.ErrOffline):
		task.State = "offline"
	case err != nil:
		task.State = "failed"
	default:
		task.State = "generated"
	}
	_, saveErr := s.generations(task)
	return saveErr
}

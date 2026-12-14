package assistant

import (
	"context"
	"errors"
	"net/http"
	"time"

	"wechat-bot/internal/workbench/bilibili"
)

var errReadingChanged = errors.New("作品解读已变化，请重新打开作品核对后生成")

func interpretationName(base string, obs videoObservation, noteRevision, note, persona string) string {
	if obs.AudioID != "" {
		base = videoHash(base, obs.AudioID)
	}
	return "understanding-" + videoHash(base, obs.CID, obs.Captured, noteRevision, note, persona) + ".bin"
}

// Only a published interpretation is eligible. Looking up text never starts
// video playback or vision. Keep the text out of persisted review jobs.
type replyReading struct{ proof, text string }

func (s *reviewer) reading(q reviewRequest, set bilibili.ReviewSet, pin interaction) (replyReading, error) {
	var empty replyReading
	if q.target("1").dynamicDraft() || !pin.UseReading || set.AID == "" || pin.Config == "" {
		return empty, nil
	}
	base := observationKey(q.Account, q.Login, q.Work, set.AID, set.Title, set.Description, pin.Config, pin.Station)
	var obs videoObservation
	if err := s.record("frames-"+base+".bin", &obs, nil); err != nil || obs.Summary == "" {
		return empty, err
	}
	name := interpretationName(base, obs, set.NoteVersion, set.Note, pin.Persona)
	var text string
	if err := s.record(name, &text, nil); err != nil || text == "" {
		return empty, err
	}
	return replyReading{videoHash(name, false), text}, nil
}

func (s *reviewer) checkReading(q reviewRequest, set bilibili.ReviewSet, pin interaction, reading replyReading) error {
	if reading.proof == "" {
		return nil
	}
	current, err := s.reading(q, set, pin)
	if err != nil {
		return err
	}
	if current != reading {
		return errReadingChanged
	}
	return nil
}

func (s *reviewer) replyDraft(ctx context.Context, q reviewRequest, set bilibili.ReviewSet, t bilibili.ReviewTarget, pin interaction, reading replyReading) (suggestion, error) {
	input := generateRequest{Target: q.target(t.ID), Revision: pin.Config, expectedStation: pin.Station, expectedPersona: pin.Persona,
		Comment: prompt{Author: t.Author, Message: t.Text, Root: t.RootText, OwnerNote: set.Note, Observation: t.Observation, Understanding: reading.text}}
	if input.Target.dynamicDraft() {
		input.Comment.DynamicText = set.Description
		input.Comment.OwnerNote, input.Comment.Understanding = "", ""
	}
	if input.Target.dynamicDraft() || reading.proof != "" || s.app == "douyin" {
		input.guard = func(ctx context.Context) error {
			if !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
				return errReviewStale
			}
			return s.checkReading(q, set, pin, reading)
		}
	}
	return s.generate(ctx, input)
}

// Single replies opt into exactly the interpretation shown in the work panel.
// Reconstruct both the target and its evidence from the active local account.
func (s *reviewer) registerWorkDraft(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/work-draft", func(w http.ResponseWriter, r *http.Request) {
		var in pictureRequest
		if !readRequest(r, &in) || in.Login == "" || in.Confirm == "" || !in.target(in.Comment).valid() || !s.allowed(in.target(in.Comment)) {
			respond(w, nil, errReadingChanged)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		out, err := s.workDraft(ctx, in)
		respond(w, out, err)
	})
}

func (s *reviewer) workDraft(ctx context.Context, in pictureRequest) (suggestion, error) {
	var empty suggestion
	q := in.reviewRequest
	cfg, err := s.read()
	if err != nil || cfg.Revision != in.Revision {
		return empty, errChanged
	}
	pin := interaction{Config: cfg.Revision}
	if _, err = s.pinModel(ctx, cfg, &pin); err != nil {
		return empty, err
	}
	if cfg.Source == "station" && !pin.UseReading {
		return empty, errors.New("请使用配套工作站并开启本人视频解读后再生成回复")
	}
	set, err := s.lib.Review(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return empty, err
	}
	t, ok := set.Targets[in.Comment]
	if !ok || set.Checked != in.Checked || t.Text == "" && t.Pictures == 0 {
		return empty, errReviewStale
	}
	reading, err := s.reading(q, set, pin)
	if err != nil {
		return empty, err
	}
	if in.Confirm == "" || reading.proof != in.Confirm {
		return empty, errReadingChanged
	}
	if t.Pictures > 0 && !pin.AllowPictures || !s.includePicture(q, &t, pin.Config, pin.Station) {
		return empty, errPicturePending
	}
	return s.replyDraft(ctx, q, set, t, pin, reading)
}

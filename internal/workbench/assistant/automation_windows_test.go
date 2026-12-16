package assistant

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbenchlink"
)

type simulatedAuto struct {
	sampleReview
	posted atomic.Int32
}

func (l *simulatedAuto) CurrentLogin(mid, login string) bool { return mid == "109" && login == "login" }
func (l *simulatedAuto) SyncVideos(context.Context, string, string) ([]string, error) {
	return []string{"BV1DEMO00001"}, nil
}
func (l *simulatedAuto) SyncComments(context.Context, string, string, string) error { return nil }
func (l *simulatedAuto) Review(context.Context, string, string, string) (bilibili.ReviewSet, error) {
	set := bilibili.ReviewSet{Checked: 1, AID: "123"}
	for _, t := range []bilibili.ReviewTarget{
		{ID: "11", Created: 105, Text: "old"},
		{ID: "12", Created: 106, Text: "new"},
		{ID: "13", Created: 107, Text: "literal %_"},
		{ID: "14", Created: 108, Text: "draft"},
		{ID: "15", Created: 111, Text: "next"},
		{ID: "16", Text: "unknown time"},
		{ID: "17", Created: 107, Text: "unrecognized picture", Pictures: 1, Keys: "abc"},
		{ID: "18", Created: 107, Text: "missing picture", Missing: true},
	} {
		t.Root, t.Identity = t.ID, "proof"
		set.Items = append(set.Items, t)
	}
	return set, nil
}
func (l *simulatedAuto) Submit(ctx context.Context, in bilibili.Submission, reserve func() error) bilibili.Outcome {
	if e := reserve(); e != nil {
		return bilibili.Outcome{State: "not_submitted"}
	}
	l.posted.Add(1)
	return bilibili.Outcome{State: "accepted", ReplyID: "100"}
}

func TestAutoReplyBoundaries(t *testing.T) {
	for _, mode := range []string{"complete", "stop", "model", "persona", "source", "reading", "withoutGrant", "olderStation"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			lib := &simulatedAuto{}
			s := &reviewer{New(base, "bilibili"), lib, t.Context()}
			s.ActiveAccount = func() (string, error) { return "109", nil }
			q := reviewRequest{Account: "109", Login: "login", Work: "BV1DEMO00001"}
			var grant workbenchlink.Grant
			var calls atomic.Int32
			var changed atomic.Bool
			started, release := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req, e := grant.Read(r.Body)
				if e != nil {
					t.Error(e)
					return
				}
				reply := workbenchlink.Reply{Model: "test-model"}
				reply.Meter.StationRevision, reply.Meter.PersonaVersion = "m1", "p1"
				switch req.Operation {
				case "status":
				case "review-context":
					reply.WorkVideoAvailable = mode != "withoutGrant"
					reply.ReadingAvailable = mode != "olderStation"
					if changed.Load() {
						if mode == "persona" {
							reply.Meter.PersonaVersion = "p2"
						} else {
							reply.Meter.StationRevision = "m2"
						}
					}
				case "draft":
					want := "synthetic interpretation"
					if mode == "withoutGrant" || mode == "olderStation" {
						want = ""
					}
					if req.Comment.Understanding != want {
						t.Error("incorrect work interpretation")
					}
					if req.ExpectedStation != "m1" || req.ExpectedPersona != "p1" || !req.Inherit {
						t.Error("unpinned request")
					}
					if calls.Add(1) == 1 {
						close(started)
						select {
						case <-release:
						case <-time.After(6 * time.Second):
							t.Error("blocked")
						}
					}
					reply.Text = "synthetic answer"
				default:
					t.Error(req.Operation)
				}
				grant.Write(w, req, reply)
			}))
			defer srv.Close()
			var err error
			grant, err = workbenchlink.Publish(base, srv.Listener.Addr().(*net.TCPAddr).Port)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := s.connect(t.Context(), settings{Options: Options{Source: "station", Inherit: true}}, false)
			if err != nil {
				t.Fatal(err)
			}
			in := interactionRequest{Account: q.Account, Login: q.Login, Key: "replies", Action: "preview"}
			preview, err := s.control(t.Context(), lib, in)
			if err != nil {
				t.Fatal(err)
			}
			in.Action, in.Confirm = "enable", preview.(map[string]string)["proof"]
			changed.Store(true)
			if _, err = s.control(t.Context(), lib, in); !errors.Is(err, errConflict) {
				t.Fatal("stale model confirmation accepted", err)
			}
			changed.Store(false)
			v := interaction{interactionView: interactionView{Revision: "run", Replies: true, Keywords: "%_"}, Config: cfg.Revision, UseReading: mode != "withoutGrant" && mode != "olderStation", Station: "m1", Persona: "p1", Login: q.Login, ReplySince: 100, Through: 105}
			baseKey := observationKey(q.Account, q.Login, q.Work, "123", "", "", cfg.Revision, "m1")
			var frames videoObservation
			publish := func(cid string) {
				t.Helper()
				if err := s.record("frames-"+baseKey+".bin", &frames, func() error {
					frames = videoObservation{CID: cid, Summary: "raw observation", Captured: time.Now().UTC()}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			publish("100")
			var text string
			if err := s.record(interpretationName(baseKey, frames, "", "", "p1"), &text, func() error { text = "synthetic interpretation"; return nil }); err != nil {
				t.Fatal(err)
			}
			var pinned interaction
			current, e := s.read()
			if e != nil {
				t.Fatal(e)
			}
			if _, err := s.pinModel(t.Context(), current, &pinned); err != nil || pinned.UseReading != v.UseReading {
				t.Fatal("reading capability or consent mismatch", err)
			}
			var disk interaction
			if err = s.record(q.controls(), &disk, func() error { disk = v; return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err = s.draft(q.target("14"), &Draft{Text: "manual"}); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- s.scan(t.Context(), lib, q, v, 110) }()
			select {
			case <-started:
			case err = <-done:
				t.Fatal("missing draft", err)
			case <-time.After(5 * time.Second):
				t.Fatal("no model request")
			}
			switch mode {
			case "reading":
				publish("101")
			case "stop":
				var other interaction
				if err = s.record(q.controls(), &other, func() error { other.stop(""); return nil }); err != nil {
					t.Fatal(err)
				}
			case "model", "persona":
				changed.Store(true)
			case "source":
				if _, err = s.configure(settings{Options: Options{Revision: cfg.Revision, Source: "independent", Provider: "compatible", Model: "new", Base: "http://127.0.0.1:1/v1", Thinking: "off"}}, false); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "stop" || mode == "source" {
				select {
				case err = <-done:
				case <-time.After(4 * time.Second):
					t.Fatal("active generation not cancelled")
				}
				close(release)
			} else {
				close(release)
				err = <-done
			}
			if calls.Load() != 1 {
				t.Fatal("unexpected generation", calls.Load())
			}
			if mode == "complete" || mode == "withoutGrant" || mode == "olderStation" {
				if err != nil || lib.posted.Load() != 1 {
					t.Fatal("expected automatic submission", err)
				}
				book, e := s.book(q)
				if e != nil || len(book.Rounds) != 1 || book.Rounds[0].Items[0].ID != "12" {
					t.Fatal("incorrect window or target", e)
				}
				if err = s.scan(t.Context(), lib, q, v, 110); err != nil || calls.Load() != 1 || lib.posted.Load() != 1 {
					t.Fatal("replayed reply", err)
				}
			} else if err == nil || lib.posted.Load() != 0 {
				t.Fatal("late reply was not blocked", err)
			}
		})
	}
}

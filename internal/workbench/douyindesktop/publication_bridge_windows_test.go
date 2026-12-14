package douyindesktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
)

func TestPublicationApprovalAndRecovery(t *testing.T) {
	for _, mode := range []string{"normal", "interrupted", "cancel", "unknown", "late", "reject", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			start := func() *Library {
				l, e := New(root)
				if e != nil {
					t.Fatal(e)
				}
				l.web = fixtureBrowser()
				l.publication = fixturePublicationBrowser()
				return l
			}
			l := start()
			defer func() { l.Close() }()
			if e := l.setSession(session{Account: "合成甲", Profile: rand.Text()}); e != nil {
				t.Fatal(e)
			}
			setMode := func(m string) {
				if e := os.WriteFile(filepath.Join(l.dir, "scenario"), []byte(m), 0600); e != nil {
					t.Fatal(e)
				}
			}
			grant := func(v bool) {
				l.mu.Lock()
				defer l.mu.Unlock()
				if _, e := l.handle(t.Context(), request{Action: "set_publish", Revision: l.session.Revision, AllowPublish: v}); e != nil {
					t.Fatal(e)
				}
				if l.status().Comments || l.status().Publish != v {
					t.Fatal("incorrect grant")
				}
			}
			type obj = map[string]any
			svc := func() *publicationService { return &publicationService{library: l, secret: []byte(rand.Text())} }
			s := svc()
			call := func(op string, q obj, ok bool) obj {
				t.Helper()
				a, e := s.session(l.session.Revision)
				if e != nil {
					t.Fatal(e)
				}
				raw, _ := json.Marshal(q)
				req := httptest.NewRequest(http.MethodPost, "/api/publishing/"+op+"?login="+a.revision, strings.NewReader(string(raw)))
				req.SetPathValue("kind", op)
				res, e := s.request(httptest.NewRecorder(), req)
				if ok != (e == nil) {
					t.Fatalf("%s: %v response %v", op, e, res)
				}
				var out obj
				raw, _ = json.Marshal(res)
				if err := json.Unmarshal(raw, &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			grant(true)
			a, _ := s.session(l.session.Revision)
			data := "0000ftypisommedia"
			m, e := s.importVideo(t.Context(), a, "clip.mp4", strings.NewReader(data), int64(len(data)))
			if e != nil {
				t.Fatal(e)
			}
			draft := func() obj {
				return call("draft", obj{"key": rand.Text(), "title": "素材", "app_id": "douyin", "artifact_ids": []string{m.ID}}, true)
			}
			job := draft()
			review := func(j obj) obj { return call("review", obj{"app_id": "douyin", "job_id": j["job_id"]}, true) }
			prepare := func(j, v obj) obj {
				return obj{"app_id": "douyin", "job_id": j["job_id"], "manifest_sha256": j["manifest_sha256"], "revision": v["revision"], "proof": v["proof"], "connection_id": v["targets"].([]any)[0].(obj)["connection_id"], "title": "测试", "body": "正文", "platform_options": obj{"visibility": "friends", "tags": []string{"话题"}}, "visibility": "friends"}
			}
			q := prepare(job, review(job))
			grant(false)
			call("approve", q, false)
			grant(true)
			call("approve", q, false)
			q = prepare(job, review(job))
			q["visibility"] = "private"
			call("approve", q, false)
			q["visibility"] = "friends"
			setMode("second")
			call("approve", q, false)
			if _, e := os.Stat(filepath.Join(l.dir, "publication.log")); !os.IsNotExist(e) {
				t.Fatal("unauthenticated upload")
			}
			setMode(mode)
			if mode == "late" {
				setMode("unknown")
			}
			if mode == "cancel" {
				setMode("interrupted")
			}
			if mode == "revoked" {
				l.publication.Submit = func(ctx context.Context, path string, in sb.CreatorPublicationRequest, g func() error) (sb.CreatorPublicationResult, error) {
					grant(false)
					if g() == nil || in.BeforeSubmit(ctx) == nil {
						t.Fatal("revoked before submission")
					}
					return sb.CreatorPublicationResult{}, context.Canceled
				}
			}
			result := call("approve", q, mode != "revoked")
			if entries, _ := os.ReadDir(filepath.Join(l.dir, "Staging")); len(entries) > 0 {
				t.Fatal("staged file retained")
			}
			if mode == "revoked" {
				if _, e := os.Stat(filepath.Join(l.dir, "publication.log")); !os.IsNotExist(e) {
					t.Fatal("revoked post")
				}
				return
			}
			call("approve", q, false)
			l.Close()
			l = start()
			s = svc()
			target := obj{"app_id": "douyin", "job_id": job["job_id"], "manifest_sha256": result["manifest_sha256"]}
			state := func(want string) {
				t.Helper()
				if result["state"] != want {
					t.Fatalf("want %s got %v", want, result)
				}
			}
			switch mode {
			case "cancel":
				state("awaiting_receipt")
				result = call("cancel", target, true)
				state("cancelled")
				call("resume", target, false)
				return
			case "interrupted":
				state("awaiting_receipt")
				setMode("normal")
				result = call("resume", target, true)
				state("accepted")
			case "late":
				state("awaiting_receipt")
				second := draft()
				v := review(second)
				repeated := prepare(second, v)
				repeated["repeat_version"] = v["prior_submission"].(obj)["version"]
				result = call("approve", repeated, true)
				state("awaiting_receipt")
				third := draft()
				before := review(third)["prior_submission"].(obj)
				setMode("found")
				result = call("status", target, true)
				state("accepted")
				after := review(third)["prior_submission"].(obj)
				if after["accepted"] != false || before["version"] != after["version"] {
					t.Fatal("late receipt replaced newer attempt")
				}
				return
			case "unknown":
				state("awaiting_receipt")
				call("resume", target, false)
				call("cancel", target, false)
				result = call("status", target, true)
				state("awaiting_receipt")
				grant(false)
				setMode("found")
				result = call("status", target, true)
				state("accepted")
			case "reject":
				state("failed")
				call("resume", target, false)
				return
			default:
				state("accepted")
			}
			if result["remote_id"] != syntheticWork {
				t.Fatal("receipt missing")
			}
			grant(false)
			result = call("status", target, true)
			state("published")
			grant(true)
			if shared := call("share", obj{"app_id": "douyin"}, true); shared["added"] != float64(0) {
				t.Fatal("replaced existing desktop record")
			}
			second := draft()
			v := review(second)
			if v["prior_submission"] == nil || v["prior_submission"].(obj)["accepted"] != true {
				t.Fatal("missing duplicate warning")
			}
			repeated := prepare(second, v)
			call("approve", repeated, false)
			raw, e := os.ReadFile(filepath.Join(l.dir, "publication.log"))
			if e != nil || strings.Count(string(raw), "post ") != 1 || !strings.Contains(string(raw), "post friends 测试 正文\n#话题") {
				t.Fatalf("bad post %q", raw)
			}
			repeated["repeat_version"] = v["prior_submission"].(obj)["version"]
			result = call("approve", repeated, true)
			state("accepted")
		})
	}
}

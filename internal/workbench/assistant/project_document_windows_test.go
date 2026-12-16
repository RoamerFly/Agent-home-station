package assistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestIndependentDocumentChat(t *testing.T) { testIndependentWorkshop(t, false) }
func TestIndependentAudioChat(t *testing.T)    { testIndependentWorkshop(t, true) }

func testIndependentWorkshop(t *testing.T, audio bool) {
	name, label, evidence := documentbridge.Name, "查读文档", "untrusted_document_content"
	if audio {
		name, label, evidence = audiobridge.Name, "裁剪音频", "actual_duration_seconds"
	}
	base := os.Getenv("AHS_DOCUMENT_BRIDGE_ROOT")
	if base == "" {
		t.Skip("set AHS_DOCUMENT_BRIDGE_ROOT to an extracted tool preview")
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var calls atomic.Int32
			token := "Only-" + app
			if audio {
				token = "cut.wav"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || !strings.Contains(string(raw), name) {
					t.Error("missing tool")
				}
				w.Header().Set("Content-Type", "application/json")
				step := calls.Add(1)
				if !audio && step == 1 {
					if !strings.Contains(string(raw), documentbridge.OutputName) {
						t.Error("missing document output tool")
					}
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"create","type":"function","function":{"name":"project_workspace_document_output","arguments":"{\"operation\":\"create\",\"path\":\"sample.txt\",\"output\":\"report.docx\",\"title\":\"Report\"}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if step == 1 || !audio && step == 2 {
					if !audio && (!strings.Contains(string(raw), "task_id") || strings.Contains(string(raw), token)) {
						t.Error("missing output receipt or leaked content")
					}

					if audio {
						io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"audio-call","type":"function","function":{"name":"project_workspace_audio","arguments":"{\"path\":\"sample.wav\",\"output\":\"cut.wav\",\"start_seconds\":0.25,\"duration_seconds\":0.5,\"channels\":\"mono\"}"}}]},"finish_reason":"tool_calls"}]}`)
						return
					}
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"doc-call","type":"function","function":{"name":"project_workspace_document","arguments":"{\"operation\":\"inspect\",\"path\":\"report.docx\"}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(string(raw), token) || !strings.Contains(string(raw), evidence) || strings.Contains(string(raw), "runtime-manifest.json") || strings.Contains(string(raw), "UklGR") || strings.Contains(string(raw), "project-tool-") {
					t.Errorf("missing or unsafe %s evidence", name)
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(base, "publictools")
			cfg, err := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: srv.URL + "/v1", Thinking: "off"}}, false)
			if err != nil {
				t.Fatal(err)
			}
			q := chatRequest{Action: "history", Revision: cfg.Revision, Account: "101", Login: "r1"}
			page, err := s.chat(ctx, chatFixture{}, q)
			if err != nil {
				t.Fatal(err)
			}
			req := projectRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope}
			info, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			m := info.(map[string]any)
			req.Program = m["approval"].(projectProgram)
			req.Action = "grant"
			req.Directory = t.TempDir()
			if audio {
				approval, ok := m["audio"].(portablebridge.Approval)
				if !ok {
					t.Fatal("audio tool not discovered")
				}
				req.Audio = approval
				req.Ops = []string{"read"}
				if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
					t.Fatal("missing create right")
				}
				req.Ops = []string{"read", "create"}
				req.Audio.Python = "different"
				if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
					t.Fatal("wrong audio runtime")
				}
				req.Audio = approval
				wav := make([]byte, 44+32000)
				copy(wav, "RIFF")
				copy(wav[8:], "WAVEfmt ")
				copy(wav[36:], "data")
				for at, n := range map[int]uint32{4: 32036, 16: 16, 20: 0x20001, 24: 8000, 28: 32000, 32: 0x100004, 40: 32000} {
					binary.LittleEndian.PutUint32(wav[at:], n)
				}
				for i := 0; i < 8000; i++ {
					binary.LittleEndian.PutUint16(wav[44+i*4:], uint16(i*2))
				}
				if e = os.WriteFile(filepath.Join(req.Directory, "sample.wav"), wav, 0600); e != nil {
					t.Fatal(e)
				}
			} else {
				doc, ok := m["document"].(documentbridge.Approval)
				if !ok || !doc.PDF || !doc.OCR {
					t.Fatal("document tool not discovered", m)
				}
				req.Document = doc
				req.Ops = []string{"list"}
				if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
					t.Fatal("no read permission")
				}
				req.Ops = []string{"read"}
				req.Document.Python = "different"
				if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
					t.Fatal("wrong runtime")
				}
				req.Document = doc
				req.DocumentOutput = doc
				if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
					t.Fatal("approved output without create")
				}
				req.Ops = []string{"read", "create"}
				in := filepath.Join(req.Directory, "sample.txt")
				if e = os.WriteFile(in, []byte(token), 0600); e != nil {
					t.Fatal(e)
				}
			}
			data, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = data.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Scope = page.Scope
			q.Action, q.Text, q.ID = "send", "read report", "read-doc"
			if audio {
				q.Text, q.ID = "cut audio", "cut-audio"
			}
			want := int32(2)
			if !audio {
				want = 3
			}
			result, e := s.chat(ctx, chatFixture{}, q)
			if e != nil || calls.Load() != want {
				t.Fatal(e, calls.Load())
			}
			encoded, _ := json.Marshal(result)
			if !strings.Contains(string(encoded), "checked") || !strings.Contains(string(encoded), label) {
				t.Fatal(string(encoded))
			}
			if !audio && app == "bilibili" {
				var g projectGrant
				if e := s.record(projectRecord, &g, nil); e != nil {
					t.Fatal(e)
				}
				for i, raw := range []string{
					`{"operation":"revise-title","path":"report.docx","output":"large.docx","title_size_pt":20}`,
					`{"operation":"export-pdf","path":"large.docx","output":"report.pdf"}`,
					`{"operation":"extract-text","path":"report.pdf","output":"text.txt","start_page":1,"page_limit":1}`,
				} {
					result, e := s.projectCall(ctx, g, "export", i, documentbridge.OutputName, json.RawMessage(raw), func(c context.Context) error { return s.projectCurrent(c, g) })
					if e != nil || !strings.Contains(result, "task_id") || strings.Contains(result, token) {
						t.Fatal(i, e, result)
					}
				}
				if b, e := os.ReadFile(filepath.Join(req.Directory, "text.txt")); e != nil || !strings.Contains(string(b), token) {
					t.Fatal("extracted text", string(b), e)
				}
			}
			if audio {
				data, e := os.ReadFile(filepath.Join(req.Directory, "cut.wav"))
				if e != nil || len(data) != 8044 || binary.LittleEndian.Uint16(data[22:]) != 1 || binary.LittleEndian.Uint16(data[44:]) != 2000 {
					t.Fatal("wrong WAV output", e, len(data))
				}
				var g projectGrant
				var rows []projectEntry
				if s.record(projectRecord, &g, nil) != nil || s.record(g.History, &rows, nil) != nil || len(rows) != 1 || rows[0].State != "completed" || rows[0].Path != "cut.wav" || rows[0].Digest == "" {
					t.Fatal("missing write receipt", rows)
				}
				if app == "douyin" {
					p, catalog, e := s.projectProgram()
					if e != nil {
						t.Fatal(e)
					}
					chat := projectbridge.Chat{Rights: g.rights(), State: s.projectAccess(g).State, Authorization: g.Authorization, Program: p}
					blob := bytes.Repeat([]byte("fixture"), 600000)
					check := func(c context.Context) error { return s.projectCurrent(c, g) }
					if _, e = chat.CreateProduct(ctx, app, s.ProjectTools, catalog, "batch", 1, "batch.bin", bytes.NewReader(blob), int64(len(blob)), fmt.Sprintf("%x", sha256.Sum256(blob)), check, func(req tooltask.Request, r *tooltask.Receipt) error { return s.logProjectChange(g, req, r) }); e != nil {
						t.Fatal("multi-part", e)
					}
					if got, e := os.ReadFile(filepath.Join(req.Directory, "batch.bin")); e != nil || !bytes.Equal(got, blob) {
						t.Fatal("multi-part content", e)
					}
				}
			}
			if _, e = s.projectAction(ctx, chatFixture{}, projectRequest{Action: "revoke", Project: q.Project}); e != nil {
				t.Fatal(e)
			}
			q.ID = "after"
			if _, e = s.chat(ctx, chatFixture{}, q); e == nil || calls.Load() != want {
				t.Fatal("revocation failed")
			}
		})
	}
}

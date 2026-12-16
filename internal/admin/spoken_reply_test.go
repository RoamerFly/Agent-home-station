package admin

import (
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/bot"
)

func TestSpokenReplyRequiresSettledReceipts(t *testing.T) {
	ok := bot.RoundReceipt{Kind: "voice", State: "accepted", ServerID: "synthetic"}
	if !acceptedSpokenReply([]bot.RoundReceipt{ok}) {
		t.Fatal("confirmed voice ignored")
	}
	for _, rows := range [][]bot.RoundReceipt{nil, {{Kind: "file", State: "accepted", ServerID: "synthetic"}}, {ok, {Kind: "voice", State: "accepted"}}, {ok, {Kind: "voice", State: "pending"}}} {
		if acceptedSpokenReply(rows) {
			t.Fatal("unconfirmed voice treated as delivered")
		}
	}
}

func TestDesktopPrivateVoiceLibraryScope(t *testing.T) {
	f, p := trustedAgent(t)
	m := f.manager
	original := m.dir
	defer func() { m.dir = original }()
	data := filepath.Join(t.TempDir(), "data")
	m.dir = filepath.Join(data, "applications", "wechat", "legacy-admin")
	workspace := filepath.Join(data, "workspaces", "wechat")
	root := filepath.Join(data, "voices", "rvc", "private-voice-library")
	for _, dir := range []string{m.dir, workspace, root} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(workspace, "voice-library-root")
	set := func(path string) {
		if err := os.WriteFile(marker, []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set(root)
	if got, err := p.voiceLibraryRoot(false); err != nil || got != root {
		t.Fatal(got, err)
	}
	old := p.trace
	p.trace.Account = "different"
	if _, err := p.voiceLibraryRoot(false); err == nil {
		t.Fatal("foreign account accepted")
	}
	p.trace = old
	p.trace.Sender = "not-owner"
	if _, err := p.voiceLibraryRoot(false); err == nil {
		t.Fatal("non-owner accepted")
	}
	p.trace = old
	for _, other := range []string{filepath.Dir(root), filepath.Join(data, "secrets"), filepath.Join(root, "other")} {
		set(other)
		if _, err := p.voiceLibraryRoot(false); err == nil {
			t.Fatal("other directory accepted")
		}
	}
}

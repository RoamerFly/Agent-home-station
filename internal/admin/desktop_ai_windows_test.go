package admin

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/workbenchlink"
)

type testDesktopBridge struct{ windowsBridge }

func (testDesktopBridge) snapshot(_ context.Context, _ string, inherit bool) (DesktopAI, error) {
	a := DesktopAI{Source: "station", Grant: "test-grant", Station: "1", Inherit: inherit, Model: "test-model"}
	if inherit {
		a.Persona = "test-role"
	}
	return a, nil
}

func TestDesktopAIScopes(t *testing.T) {
	base := t.TempDir()
	bridge := testDesktopBridge{windowsBridge{base}}
	token := filepath.Join(base, "token")
	if err := os.WriteFile(token, []byte("synthetic-account-token"), 0600); err != nil {
		t.Fatal(err)
	}
	native := &multiNative{endpoint: "http://127.0.0.1:1", tokenFile: token}
	m, err := newManager(filepath.Join(base, "main"), filepath.Join(base, "state"), native, nil, true, nil, bridge)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = NewHandler(m, "test-password-at-least-24-bytes", ""); err != nil {
		t.Fatal(err)
	}
	save := func(m *Manager, c Config) Config {
		v, err := m.Save(ConfigInput{Config: c})
		if err != nil {
			t.Fatal(err)
		}
		if v.AI.Grant != "" || v.APIKey != "" {
			t.Fatal("sensitive view")
		}
		return v.Config
	}
	cfg := m.Config().Config
	const key = "synthetic-independent-provider"
	cfg.APIKey = key
	cfg = save(m, cfg)
	add := func(id string) *Manager {
		item, err := m.accounts.add(accountRecord{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		v := item.manager.Config()
		if v.AI == nil || v.linked() || v.KeyConfigured || v.AI.Inherit || v.Enabled {
			t.Fatal("new account copied private settings")
		}
		return item.manager
	}
	other := add("second")
	old := cloneConfig(cfg)
	cfg.AI.Source = "station"
	cfg.AI.Inherit = true
	first := save(m, cfg)
	if first.AI.Revision == "" || m.Config().KeyConfigured || !first.AI.Inherit {
		t.Fatal("station binding")
	}
	if _, err := m.Save(ConfigInput{Config: old}); err == nil {
		t.Fatal("stale form")
	}
	backup := filepath.Join(m.dir, "independent-provider.bin")
	for _, p := range []string{backup, filepath.Join(m.dir, "config.json")} {
		data, err := os.ReadFile(p)
		if err != nil || bytes.Contains(data, []byte(key)) {
			t.Fatal("credential isolation", err)
		}
	}
	add("third")
	secondary := other.Config().Config
	secondary.AI.Source = "station"
	second := save(other, secondary)
	current := func(m *Manager, c Config) bool {
		return workbenchlink.CurrentWeChat(base, scopeFor(m.dir), c.AI.Revision)
	}
	if !current(m, first) || !current(other, second) || current(m, second) {
		t.Fatal("scope collision")
	}
	before := m.currentWorkerStateDir()
	first.AI.Source = "independent"
	independent := save(m, first)
	if independent.AI.Inherit || !m.Config().KeyConfigured || current(m, first) || !current(other, second) || m.currentWorkerStateDir() == before || m.currentWorkerStateDir() == m.stateDir {
		t.Fatal("account isolation on return")
	}
	if _, err = os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("temporary credential retained")
	}

}

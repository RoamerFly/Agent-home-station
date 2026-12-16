package station

import "testing"

func TestLocalModelSwitchNeverReusesAnotherEndpointKey(t *testing.T) {
	store := newLocalModelStore(t.TempDir())
	initial, err := store.View()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Save(LocalModelInput{LocalModelSettings: initial, APIKey: "synthetic-cloud-model-key"})
	if err != nil {
		t.Fatal(err)
	}
	local := saved
	local.BaseURL = "http://127.0.0.1:18088/v1"
	if _, err = store.Save(LocalModelInput{LocalModelSettings: local, APIKey: "synthetic-local-model-key"}); err == nil {
		t.Fatal("deepseek accepted HTTP")
	}
	local.Provider = "openai-compatible"
	if _, err = store.Save(LocalModelInput{LocalModelSettings: local}); err == nil {
		t.Fatal("cloud key reused")
	}
	if retained, err := store.View(); err != nil || retained != saved {
		t.Fatal("unexpected settings changed", err)
	}
	local, err = store.Save(LocalModelInput{LocalModelSettings: local, APIKey: "synthetic-local-model-key"})
	if err != nil {
		t.Fatal(err)
	}
	if _, snapshot, err := store.ClientSnapshot(); err != nil || snapshot != local {
		t.Fatal("local configuration did not persist", err)
	}
	local.BaseURL = "http://127.0.0.1:18089/v1"
	if _, err = store.Save(LocalModelInput{LocalModelSettings: local}); err == nil {
		t.Fatal("reused key on another port")
	}
	if cleared, err := store.Save(LocalModelInput{LocalModelSettings: local, ClearKey: true}); err != nil || cleared.KeyConfigured {
		t.Fatal("clear key while switching", err)
	}
}

package starters

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVideoRecipe(t *testing.T) {
	v, err := TextVideo()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("1", 64)
	inputs := map[string]json.RawMessage{"prompt": []byte(`"海边的云"`), "seed": []byte("4294967295")}
	if _, err = v.Prepare(id, inputs); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{}`, `{"prompt":null}`, `{"prompt":"  "}`, `{"prompt":"ok","steps":1.2}`, `{"prompt":"ok","seed":4294967296}`, `{"prompt":"ok","width":"768"}`, `{"prompt":"ok","filename_prefix":"other"}`} {
		var fields map[string]json.RawMessage
		if err = json.Unmarshal([]byte(bad), &fields); err != nil {
			t.Fatal(err)
		}
		if _, err = v.Prepare(id, fields); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

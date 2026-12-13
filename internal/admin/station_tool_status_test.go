package admin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCompactStationToolStatusFitsFeedback(t *testing.T) {
	views := make([]stationToolView, 15)
	for i := range views {
		raw, _ := json.Marshal(map[string]any{"id": fmt.Sprintf("tool-%02d", i), "name": "工具", "installed": true, "enabled": true, "state": "running", "runtime_ready": true, "voice_profiles": strings.Repeat("x", 10000)})
		if err := json.Unmarshal(raw, &views[i]); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.Marshal(map[string]any{"tools": compactStationToolStatus(views)})
	if err != nil || len(encoded) >= 5500 || strings.Contains(string(encoded), "voice_profiles") || !strings.Contains(string(encoded), `"runtime_ready":true`) {
		t.Fatalf("status list exceeds feedback budget: bytes=%d err=%v", len(encoded), err)
	}
}

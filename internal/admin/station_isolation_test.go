package admin

import (
	"os"
	"testing"
)

// The desktop station may accept a loopback session without a password.
// Only a test that explicitly installs its own server may use this bridge.
func TestMain(m *testing.M) {
	if err := os.Setenv("AGENT_STATION_URL", "disabled"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestAdminFixtureHasNoDefaultStation(t *testing.T) {
	if base := (&permittedTools{}).stationToolBaseURL(); base != "" {
		t.Fatal("test process inherited a workstation endpoint")
	}
}

package station

import (
	"net/http"
	"testing"
)

func TestSharedSpeechRequiresCurrentAuthorization(t *testing.T) {
	f, backend := newLocalTTSFixture(t)
	catalog := func() string {
		code, out := f.request("GET", sharedSpeechRoute, nil, true)
		stamp, _ := out["authorization"].(string)
		if code != http.StatusOK || len(stamp) != 64 {
			t.Fatal("speech catalog unavailable", code)
		}
		return stamp
	}
	args := speechFixtureRequest()
	original := catalog()
	deny := func() {
		code, out := f.request("POST", sharedSpeechRoute, args, true)
		if code == http.StatusOK || out["wav_base64"] != nil {
			t.Fatal("unverified speech returned", code)
		}
	}
	deny()
	args["authorization"] = original
	audioConsent(t, f, false)
	if code, out := f.request("GET", sharedSpeechRoute, nil, true); code != http.StatusForbidden || out["voices"] != nil {
		t.Fatal("disabled voices returned")
	}
	audioConsent(t, f, true)
	deny()
	if backend.calls.Load() != 0 {
		t.Fatal("expired request reached backend")
	}
	args["authorization"] = catalog()
	code, out := f.request("POST", sharedSpeechRoute, args, true)
	if code != http.StatusOK || out["authorization"] != args["authorization"] || out["wav_base64"] == nil || backend.calls.Load() != 1 {
		t.Fatal("valid synthesis lost", code)
	}
	f.handler.chat.projectTools.tts = revokeSpeechBackend{backend, func() { audioConsent(t, f, false) }}
	deny()
	if backend.calls.Load() != 2 {
		t.Fatal("late authorization check not reached")
	}
}

package biliplatform

import (
	"context"
	"net/url"
	"testing"
)

func TestOwnedVideoRequiresSelectedWork(t *testing.T) {
	const id = "BV1DEMO00001"
	data := map[string]any{"bvid": id, "aid": "9007199254740993", "owner": map[string]any{"mid": "123"}}
	get := func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		if path != "/x/web-interface/view" || q.Get("bvid") != id {
			t.Fatal(path, q)
		}
		return data, nil
	}
	if video, err := OwnedVideo(t.Context(), get, "123", id, "9007199254740993"); err != nil || video.OID != "9007199254740993" {
		t.Fatal(video, err)
	}
	for _, tc := range []struct{ mid, bvid, aid, expected string }{
		{"123", "BV1DEMO00002", "42", "42"}, {"123", "", "42", "42"}, {"123", id, "42", "43"}, {"456", id, "42", "42"}, {"123", id, "0", ""},
	} {
		data["bvid"], data["aid"] = tc.bvid, tc.aid
		if _, err := OwnedVideo(t.Context(), get, tc.mid, id, tc.expected); err == nil {
			t.Errorf("accepted mismatch: %+v", tc)
		}
	}
}

package desktop

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestWindowBoundary(t *testing.T) {
	host := "127.0.0.1:61234"
	origin := "http://" + host
	count := 0
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count++; w.WriteHeader(204) })
	h := handler(host, "synthetic", fstest.MapFS{"index.html": {Data: []byte("local")}}, api, api)
	for _, v := range []struct {
		host, origin, key string
		want              int
	}{
		{host, origin, "", 403}, {host, "https://example.invalid", "synthetic", 403}, {"example.invalid", origin, "synthetic", 403}, {host, origin, "synthetic", 204},
	} {
		req := httptest.NewRequest("POST", origin+"/api/comments", nil)
		req.Host = v.host
		req.Header.Set("Origin", v.origin)
		req.Header.Set("X-Workbench", v.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != v.want {
			t.Fatal(w.Code, v.want)
		}
	}
	if count != 1 {
		t.Fatal("unexpected call")
	}
}

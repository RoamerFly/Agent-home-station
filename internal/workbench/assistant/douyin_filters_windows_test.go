package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func changeFilterTwice(t *testing.T, svc dyService, q reviewRequest) {
	t.Helper()
	var revision string
	for _, v := range []string{"temporary", ""} {
		view, e := svc.filter(q, dyFilterRequest{Action: "keywords", Revision: revision, Keywords: &v})
		if e != nil || view.Revision == revision {
			t.Fatal(view, e)
		}
		revision = view.Revision
	}
}

type keywordFixture struct{ douyinLibrary }

func (keywordFixture) ChatOwner(login string) (string, error) {
	if login != "current" {
		return "", errConflict
	}
	return "verified", nil
}
func (keywordFixture) ChatAccount(owner, login string) bool {
	return login == "current" && owner == "verified"
}

func TestDouyinFilterSessionAndRevision(t *testing.T) {
	st := New(t.TempDir(), "douyin")
	owner := "verified"
	st.ActiveAccount = func() (string, error) { return owner, nil }
	mux := http.NewServeMux()
	st.registerDouyinReview(t.Context(), mux, keywordFixture{})
	call := func(body string, want int) interactionView {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/interaction", strings.NewReader(body)))
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		var result interactionView
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
		} else if strings.Contains(w.Body.String(), "private-keyword") {
			t.Fatal("disclosed settings")
		}
		return result
	}
	const read = `{"action":"read","login":"current"}`
	if call(read, 200).Revision != "" {
		t.Fatal("initial state")
	}
	saved := call(`{"action":"keywords","login":"current","keywords":"  private-keyword  %_   " }`, 200)
	if saved.Keywords != "private-keyword %_" || saved.Revision == "" || saved.Likes || saved.Replies {
		t.Fatal(saved)
	}
	for _, body := range []string{
		`{"action":"keywords","login":"current","keywords":"overwrite"}`,
		`{"action":"keywords","login":"current","revision":"` + saved.Revision + `"}`,
		`{"action":"read","login":"other"}`,
		`{"action":"read","login":"current","account":"verified"}`,
		`{"action":"enable","login":"current"}`,
	} {
		call(body, 409)
	}
	owner = ""
	call(read, 409)
	owner = "verified"
	if call(read, 200) != saved {
		t.Fatal("settings changed without approval")
	}
	q := reviewRequest{Account: owner, Login: "current", Work: "12"}
	svc := dyService{&reviewer{st, keywordFixture{}, t.Context()}, keywordFixture{}}
	v, e := svc.interaction(q)
	if e != nil || v.Keywords != saved.Keywords {
		t.Fatal(v, e)
	}
	job := reviewJob{reviewStatus: reviewStatus{ID: "job", State: "running"}, Scope: reviewScope{FilterRevision: v.Revision, Keywords: v.Keywords}}
	if e = st.record(q.name()+".bin", &job, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	call(`{"action":"keywords","login":"current","keywords":"","revision":"`+saved.Revision+`"}`, 200)
	if svc.checkFilter(q, job) != errFilterChanged {
		t.Fatal("pending confirmation remained valid")
	}
}

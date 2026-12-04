package station

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBiliSpaceCleanupUsesActualReverseRelationshipAndOwnRound(t *testing.T) {
	const work = "BV1GJ411x7h7"
	f := localChatFixture(t)
	ctx := t.Context()
	owner, err := f.handler.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := fmt.Sprintf(`{"rpid":100,"oid":42,"type":1,"root":0,"rcount":3,"mid":902,"ctime":%d,"member":{"uname":"第三位观众"},"content":{"message":"合成主评论"}}`, now.Unix())
	children := fmt.Sprintf(`[
 {"rpid":200,"oid":42,"type":1,"root":100,"parent":100,"mid":900,"ctime":%d,"member":{"uname":"反向拉黑者"},"content":{"message":"合成子评论"}},
 {"rpid":201,"oid":42,"type":1,"root":100,"parent":100,"mid":901,"ctime":%d,"member":{"uname":"正向拉黑者"},"content":{"message":"合成子评论"}},
 {"rpid":203,"oid":42,"type":1,"root":100,"parent":100,"mid":900,"ctime":%d,"member":{"uname":"反向拉黑者"},"content":{"message":"开启之前的合成子评论"}}
 ]`, now.Unix(), now.Unix(), now.Add(-time.Minute).Unix())
	var deletes []string
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			return `{"code":0,"data":{"replies":[` + root + `]}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"root":` + root + `,"replies":` + children + `}}`
		case biliCleanupRelationPath:
			query := r.URL.Query()
			if query.Get("w_rid") == "" || query.Get("wts") == "" {
				t.Fatal("relationship request was unsigned")
			}
			switch query.Get("mid") {
			case "900":
				return `{"code":0,"data":{"relation":{"mid":0,"attribute":0},"be_relation":{"mid":123,"attribute":128}}}`
			case "901":
				return `{"code":0,"data":{"relation":{"mid":901,"attribute":128},"be_relation":{"mid":0,"attribute":0}}}`
			case "902":
				return `{"code":0,"data":{"relation":{"mid":902,"attribute":0},"be_relation":{"mid":0,"attribute":128}}}`
			}
		case "/x/v2/reply/del":
			if err := r.ParseForm(); err != nil || r.Method != "POST" || r.Form.Get("oid") != "42" {
				t.Fatalf("incorrect platform delete: %v %v", r.Form, err)
			}
			deletes = append(deletes, r.Form.Get("rpid"))
			return `{"code":0,"data":{}}`
		}
		t.Fatalf("unexpected request %s", r.URL.Path)
		return ""
	})
	f.handler.home.biliWorkbench = b
	service := &creatorAutomation{chat: f.handler.chat}
	a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: "123", Scope: "fixture", Cookie: b.cookie()}
	a.Nav, err = b.api(ctx, "/x/web-interface/nav", nil, a.Cookie, false)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := setBiliCleanupEnabled(ctx, db, a.Scope, true, now); err != nil {
		t.Fatal(err)
	}
	if _, err := service.collect(ctx, db, a, work, false); err != nil {
		t.Fatal(err)
	}
	if err := settleCreatorRounds(ctx, db, a.Scope, now); err != nil {
		t.Fatal(err)
	}
	settings, err := readCreatorSettings(ctx, db, a.Scope)
	if err != nil || !settings.Cleanup || settings.Likes || settings.Replies {
		t.Fatalf("incorrect independent setting: %+v %v", settings, err)
	}
	round, err := dueCreatorRound(ctx, db, a.Scope, settings, time.Now())
	if err != nil || round == nil || round.Due-round.Start != int64(creatorRoundWindow/time.Second) {
		t.Fatalf("cleanup not queued in the existing window: %+v %v", round, err)
	}
	service.executeRound(ctx, db, a, settings, *round)
	if !reflect.DeepEqual(deletes, []string{"200"}) {
		t.Fatalf("automatic cleanup deleted the wrong targets: %v", deletes)
	}
	if round, err := dueCreatorRound(ctx, db, a.Scope, settings, time.Now()); err != nil || round != nil {
		t.Fatalf("finished cleanup was queued again: %+v %v", round, err)
	}

	in := biliWorkbenchInput{Action: "delete", Kind: "video", BVID: work, Root: "100", Target: "100", AccountMID: "123",
		CleanupAuthor: "902", CleanupByUID: true, RequestID: "cleanup-protect-thread"}
	if result, err := b.execute(ctx, in); err != nil || biliMap(result)["cleanup_skipped"] != true {
		t.Fatalf("root cascade was not protected: %v %v", result, err)
	}
	in.Target, in.CleanupAuthor, in.RequestID = "201", "900", "cleanup-wrong-author"
	if result, err := b.execute(ctx, in); err != nil || biliMap(result)["cleanup_skipped"] != true {
		t.Fatalf("edited author was accepted: %v %v", result, err)
	}
	in.CleanupAuthor, in.RequestID = "901", "cleanup-known-uid"
	for i := 0; i < 2; i++ {
		result, err := b.execute(ctx, in)
		if err != nil || biliMap(result)["state"] != "accepted" {
			t.Fatalf("UID deletion failed: %v %v", result, err)
		}
		if err := recordBiliCleanup(ctx, db, a.Scope, in, biliMap(result)); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(deletes, []string{"200", "201"}) {
		t.Fatalf("delete replay or wrong UID: %v", deletes)
	}
	reopened, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := readCreatorSettings(ctx, reopened, a.Scope)
	if err != nil || !persisted.Cleanup {
		t.Fatalf("cleanup preference did not survive reopening: %+v %v", persisted, err)
	}
	logs, err := biliCleanupHistory(ctx, reopened, a.Scope, 0)
	if err != nil || len(logs) != 2 {
		t.Fatalf("missing cleanup history: %+v %v", logs, err)
	}
	if logs[0].UID != "901" || logs[1].UID != "900" || logs[1].Name != "反向拉黑者" ||
		logs[1].SentAt != now.Unix() || logs[1].DeletedAt < now.UnixMilli() {
		t.Fatalf("wrong cleanup record: %+v", logs[1])
	}
	raw, _ := json.Marshal(logs[1])
	var wire map[string]any
	if json.Unmarshal(raw, &wire) != nil || len(wire) != 4 {
		t.Fatalf("unexpected history fields: %s", raw)
	}
}

func TestBiliCleanupRelationHandlesNeutralRelationshipSentinel(t *testing.T) {
	for _, tc := range []struct {
		name, outgoing, incoming, want string
	}{
		{"mutually neutral", `{"mid":0,"attribute":0}`, `{"mid":0,"attribute":0}`, "unmarked"},
		{"incoming follow", `{"mid":0,"attribute":0}`, `{"mid":123,"attribute":2}`, "unmarked"},
		{"incoming block", `{"mid":0,"attribute":0}`, `{"mid":123,"attribute":128}`, "blocked"},
		{"unaddressed incoming block", `{"mid":0,"attribute":0}`, `{"mid":0,"attribute":128}`, "unknown"},
		{"other outgoing account", `{"mid":999,"attribute":0}`, `{"mid":123,"attribute":128}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data map[string]any
			decoder := json.NewDecoder(strings.NewReader(`{"relation":` + tc.outgoing + `,"be_relation":` + tc.incoming + "}"))
			decoder.UseNumber()
			if err := decoder.Decode(&data); err != nil {
				t.Fatal(err)
			}
			if got := biliCleanupRelation(data, "123", "900"); got != tc.want {
				t.Fatalf("relation = %q, want %q", got, tc.want)
			}
		})
	}
}

package station

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/workbench/creatorledger"
)

func TestBiliSpaceCleanupManualDeleteVerifiesAuthorAndKeepsHistory(t *testing.T) {
	const work = "BV1GJ411x7h7"
	ctx := t.Context()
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
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply":
			return `{"code":0,"data":{"replies":[` + root + `]}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":3},"root":` + root + `,"replies":` + children + `}}`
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
	data := t.TempDir()
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const scope = "fixture"
	reverseDelete := biliWorkbenchInput{Action: "delete", Kind: "video", BVID: work, Root: "100", Target: "200",
		CleanupAuthor: "900", AccountMID: "123", RequestID: "manual-reverse-cleanup"}
	receipt, err := b.execute(ctx, reverseDelete)
	if err != nil || biliMap(receipt)["state"] != "accepted" {
		t.Fatalf("manual reverse cleanup failed: %v %v", receipt, err)
	}
	if err := recordBiliCleanup(ctx, db, scope, reverseDelete, biliMap(receipt)); err != nil {
		t.Fatal(err)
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
		if err := recordBiliCleanup(ctx, db, scope, in, biliMap(result)); err != nil {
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
	logs, err := biliCleanupHistory(ctx, reopened, scope, 0)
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

func TestBiliCleanupBlockRequiresAcceptedDeletionAndCurrentReverseBlock(t *testing.T) {
	const work = "BV1GJ411x7h7"
	var blocks int
	outgoing := "{\"mid\":0,\"attribute\":0}"
	reverse := "{\"mid\":123,\"attribute\":128}"
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case biliCleanupRelationPath:
			if r.URL.Query().Get("mid") != "900" {
				t.Fatalf("unexpected author: %v", r.URL.Query())
			}
			return "{\"code\":0,\"data\":{\"relation\":" + outgoing + ",\"be_relation\":" + reverse + "}}"
		case biliCleanupBlockPath:
			if err := r.ParseForm(); err != nil || r.Method != "POST" || r.Form.Get("act") != "5" ||
				r.Form.Get("fid") != "900" || r.Form.Get("csrf") == "" {
				t.Fatalf("unexpected block request: %v %v", r.Form, err)
			}
			blocks++
			outgoing = "{\"mid\":900,\"attribute\":128}"
			return "{\"code\":0}"
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	ctx := t.Context()
	data := t.TempDir()
	const fish, owner, viewer = "fish", "owner", "123"
	scope := localCheckpointKey("creator-automation-v1", fish, owner, "bilibili", viewer)
	in := biliWorkbenchInput{Action: "cleanup-block", AccountMID: viewer, CleanupAuthor: "900", RequestID: "cleaned-comment",
		BVID: work, Root: "400", Target: "401"}
	if _, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err == nil {
		t.Fatal("missing receipt allowed")
	}
	deletion := map[string]any{"action": "delete", "state": "accepted", "account_mid": viewer,
		"cleanup_record": biliCleanupRecord{UID: "900", Name: "Synthetic", SentAt: 1000, DeletedAt: 2000}}
	path := b.operationReceiptPath(in.RequestID)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	save := func() {
		t.Helper()
		raw, err := json.Marshal(deletion)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if _, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err == nil {
		t.Fatal("receipt absent in owner's cleanup history was allowed")
	}
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordBiliCleanup(ctx, db, scope, in, deletion); err != nil {
		t.Fatal(err)
	}
	db.Close()

	deletion["result"] = map[string]any{"already_deleted": true}
	save()
	if _, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err == nil {
		t.Fatal("already missing comment allowed a block")
	}
	delete(deletion, "result")
	save()
	wrongAuthor := in
	wrongAuthor.CleanupAuthor = "901"
	if _, err := b.blockCleanedAuthor(ctx, data, fish, owner, wrongAuthor); err == nil {
		t.Fatal("unrelated author allowed")
	}
	reverse = "{\"mid\":0,\"attribute\":0}"
	if got, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err != nil || got["state"] != "skipped" || blocks != 0 {
		t.Fatalf("removed reverse block was not skipped: %v %v %d", got, err, blocks)
	}
	reverse = "{\"mid\":123,\"attribute\":128}"
	if got, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err != nil || got["state"] != "accepted" || blocks != 1 {
		t.Fatalf("authorized block: %v %v %d", got, err, blocks)
	}
	if got, err := b.blockCleanedAuthor(ctx, data, fish, owner, in); err != nil || got["state"] != "already_blocked" || blocks != 1 {
		t.Fatalf("block replay: %v %v %d", got, err, blocks)
	}
}

func TestBiliCleanupRetiresOnlyAutomaticModeration(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `PRAGMA user_version=0;
INSERT INTO settings VALUES ('bili',1,1,7,10,10);
INSERT INTO round(id,scope,work,start,due,manual,state) VALUES
 ('clean','bili','BV1GJ411x7h7',1,12,0,'pending'),
 ('mixed','bili','BV1GJ411x7h7',1,12,0,'pending'),
 ('historical-mixed','bili','BV1GJ411x7h7',1,12,0,'completed'),
 ('normal','bili','BV1GJ411x7h7',1,12,0,'pending'),
 ('douyin','dy','123456',1,12,0,'pending');
INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,can_like,can_reply) VALUES
 ('bili','BV1GJ411x7h7','100','100','','',1,1,'clean','off','off',1,1),
 ('bili','BV1GJ411x7h7','101','101','','',1,1,'mixed','queued','queued',1,1),
 ('bili','BV1GJ411x7h7','102','102','','',1,1,'historical-mixed','accepted','accepted',1,1),
 ('bili','BV1GJ411x7h7','103','103','','',1,1,'normal','off','off',1,1),
 ('dy','123456','104','104','','',1,1,'douyin','queued','queued',1,1);
INSERT INTO bili_cleanup_config VALUES ('bili',1,1);
INSERT INTO bili_cleanup_target VALUES ('bili','BV1GJ411x7h7','100','900','queued'),
 ('bili','BV1GJ411x7h7','101','901','queued'),('bili','BV1GJ411x7h7','102','902','deleted');
INSERT INTO bili_cleanup_log VALUES ('bili','902','Synthetic',10,2000);`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := creatorledger.RetireBiliAutomaticCleanup(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"clean": "hidden", "mixed": "pending", "historical-mixed": "completed", "normal": "pending", "douyin": "pending"} {
		var state string
		if err := db.QueryRowContext(ctx, "SELECT state FROM round WHERE id=?", id).Scan(&state); err != nil || state != want {
			t.Fatalf("round %s: got %s, want %s (%v)", id, state, want, err)
		}
	}
	var enabled, queued int
	if err := db.QueryRowContext(ctx, "SELECT enabled FROM bili_cleanup_config").Scan(&enabled); err != nil || enabled != 0 {
		t.Fatalf("legacy cleanup still enabled: %d %v", enabled, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bili_cleanup_target WHERE state='queued'").Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("cleanup items still queued: %d %v", queued, err)
	}
	settings, err := creatorledger.ReadSettings(ctx, db, "bili")
	if err != nil || !settings.Likes || !settings.Replies || settings.Revision != 7 {
		t.Fatalf("other settings changed: %+v %v", settings, err)
	}
	round, err := creatorledger.Due(ctx, db, "bili", settings, time.Now())
	if err != nil || round == nil || round.ID != "mixed" || len(round.Comments) != 1 ||
		round.Comments[0].Like != "queued" || round.Comments[0].Reply != "queued" {
		t.Fatalf("mixed round lost unrelated work: %+v %v", round, err)
	}
	rows, err := biliCleanupHistory(ctx, db, "bili", 0)
	if err != nil || len(rows) != 1 || rows[0].UID != "902" {
		t.Fatalf("history lost: %+v %v", rows, err)
	}
}

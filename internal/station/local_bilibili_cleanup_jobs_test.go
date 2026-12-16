package station

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBiliCleanupJobResumesAndBlocksOnlyAfterVerifiedScope(t *testing.T) {
	const first, second = "BV1GJ411x7h7", "BV1xx411c7mD"
	ctx := t.Context()
	f := localChatFixture(t)
	c := &creatorAutomation{chat: f.handler.chat}
	a := creatorPlatformAccount{ID: "123", Fish: "fish", Owner: "owner",
		Scope: localCheckpointKey("creator-automation-v1", "fish", "owner", "bilibili", "123")}
	rows := map[string]string{
		"42": "{\"rpid\":100,\"root\":0,\"oid\":42,\"type\":1,\"mid\":900,\"ctime\":1234,\"rcount\":0,\"member\":{\"uname\":\"测试作者\"},\"content\":{\"message\":\"私密合成正文\"}}",
		"43": "{\"rpid\":200,\"root\":0,\"oid\":43,\"type\":1,\"mid\":900,\"ctime\":1235,\"rcount\":0,\"member\":{\"uname\":\"测试作者\"}}",
	}
	deletes, blocks, verifiedPages := 0, 0, 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		oid := r.URL.Query().Get("oid")
		switch r.URL.Path {
		case "/x/web-interface/view":
			if r.URL.Query().Get("bvid") == first {
				return "{\"code\":0,\"data\":{\"bvid\":\"BV1GJ411x7h7\",\"aid\":42,\"owner\":{\"mid\":123}}}"
			}
			return "{\"code\":0,\"data\":{\"bvid\":\"BV1xx411c7mD\",\"aid\":43,\"owner\":{\"mid\":123}}}"
		case "/x/v2/reply":
			if rows[oid] == "" {
				verifiedPages++
			}
			return "{\"code\":0,\"data\":{\"replies\":[" + rows[oid] + "]}}"
		case "/x/v2/reply/reply":
			return "{\"code\":0,\"data\":{\"page\":{\"count\":0},\"root\":" + rows[oid] + ",\"replies\":[]}}"
		case biliCleanupRelationPath:
			return "{\"code\":0,\"data\":{\"relation\":{\"mid\":0,\"attribute\":0},\"be_relation\":{\"mid\":123,\"attribute\":128}}}"
		case "/x/v2/reply/del":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			rows[r.Form.Get("oid")] = ""
			deletes++
			return "{\"code\":0}"
		case biliCleanupBlockPath:
			if deletes != 2 || verifiedPages != 2 {
				t.Fatalf("blocked before full cleanup and verification: deletes=%d verified=%d", deletes, verifiedPages)
			}
			blocks++
			return "{\"code\":0}"
		default:
			t.Fatalf("unexpected %s", r.URL.Path)
			return ""
		}
	})
	path := filepath.Join(t.TempDir(), "job.json")
	job := newBiliCleanupJob("run-one", a.ID, "", []string{first, second}, true)
	allow := func() error { return nil }
	for i := 0; i < 25 && job.Status != "completed"; i++ {
		if err := c.advanceBiliCleanupJob(ctx, b, a, job, allow); err != nil {
			t.Fatalf("step %d %s: %v", i, job.Phase, err)
		}
		if err := saveBiliCleanupJob(path, job); err != nil {
			t.Fatal(err)
		}
		var err error
		job, err = readBiliCleanupJob(path)
		if err != nil || job == nil {
			t.Fatalf("lost checkpoint: %v", err)
		}
		if i == 0 && (job.Authors["900"] == nil || job.Authors["900"].Name != "测试作者" || len(job.Pages) != 1) {
			t.Fatalf("first page checkpoint lost cursor or user: %+v", job)
		}
	}
	if job.Status != "completed" || deletes != 2 || blocks != 1 {
		t.Fatalf("incomplete: status=%s reason=%s deletes=%d blocks=%d", job.Status, job.Reason, deletes, blocks)
	}
	history, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	records, err := biliCleanupHistory(ctx, history, a.Scope, 0)
	if err != nil || len(records) != 2 {
		t.Fatalf("missing real receipts from the platform fixture: %v %v", records, err)
	}
}

func TestBiliCleanupJobPreservesNamesAndWithholdsBlocksOnIncompleteScope(t *testing.T) {
	const work = "BV1GJ411x7h7"
	for _, which := range []string{"closed", "held", "missing"} {
		t.Run(which, func(t *testing.T) {
			j := newBiliCleanupJob("incomplete", "123", "", []string{work}, true)
			j.Authors["900"] = &biliCleanupJobAuthor{UID: "900", Name: "已核实作者", Relation: "blocked", Receipt: "stored"}
			j.Pages = nil
			j.Phase = "delete"
			switch which {
			case "closed":
				j.Closed = 1
			case "held":
				j.Held = 1
			case "missing":
				j.Missing = 1
			}
			c := &creatorAutomation{}
			if err := c.deleteBiliCleanupJobComment(t.Context(), nil, creatorPlatformAccount{}, j, nil); err != nil {
				t.Fatal(err)
			}
			if j.Status != "review" || j.Phase == "block" {
				t.Fatalf("%s must prevent blocking: %+v", which, j)
			}
			path := filepath.Join(t.TempDir(), "capture.json")
			if err := saveBiliCleanupJob(path, j); err != nil {
				t.Fatal(err)
			}
			read, err := readBiliCleanupJob(path)
			if err != nil || read.Authors["900"].Name != "已核实作者" {
				t.Fatalf("name lost on resume: %v", err)
			}
			if fmt.Sprint(read.progress()["authors"]) == "[]" {
				t.Fatal("recognized author hidden from progress")
			}
		})
	}
}

func TestBiliCleanupWorkerKeepsCheckpointWhenPlatformThrottles(t *testing.T) {
	const work = "BV1GJ411x7h7"
	ctx := t.Context()
	f := localChatFixture(t)
	c := &creatorAutomation{chat: f.handler.chat}
	owner, err := c.chat.home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	b := ownBiliFixture(t, func(r *http.Request) string {
		if r.URL.Path == "/x/web-interface/view" {
			return "{\"code\":0,\"data\":{\"bvid\":\"BV1GJ411x7h7\",\"aid\":42,\"owner\":{\"mid\":123}}}"
		}
		t.Fatalf("unexpected endpoint %s", r.URL.Path)
		return ""
	})
	if err := os.WriteFile(filepath.Join(b.dir, "session.json"),
		[]byte("{\"Cookie\":\"SESSDATA=synthetic; bili_jct=synthetic\",\"MID\":\"123\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	original := b.client.Transport
	requests := 0
	b.client.Transport = biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path == "/x/v2/reply" {
			return &http.Response{StatusCode: http.StatusPreconditionFailed, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return original.RoundTrip(r)
	})
	c.chat.home.biliWorkbench = b
	path := c.cleanupJobPath(localCheckpointKey("creator-automation-v1", owner.FishID, owner.ID, "bilibili", "123"))
	job := newBiliCleanupJob("blocked-by-platform", "123", "", []string{work}, true)
	job.Authors["900"] = &biliCleanupJobAuthor{UID: "900", Name: "已核对作者", Matched: true}
	if err := saveBiliCleanupJob(path, job); err != nil {
		t.Fatal(err)
	}
	c.stepBiliCleanupJob(ctx)
	job, err = readBiliCleanupJob(path)
	if err != nil || job.Status != "cooldown" || job.RetryAt.IsZero() || len(job.Pages) != 1 || job.Authors["900"].Name != "已核对作者" {
		t.Fatalf("cooldown lost checkpoint: %+v %v", job, err)
	}
	before := requests
	c.stepBiliCleanupJob(ctx)
	if requests != before {
		t.Fatal("worker called Bilibili during cooldown")
	}
	job.Status = "paused"
	job.RetryAt = time.Time{}
	if err := saveBiliCleanupJob(path, job); err != nil {
		t.Fatal(err)
	}
	c.stepBiliCleanupJob(ctx)
	if requests != before {
		t.Fatal("paused worker called Bilibili")
	}
}

package station

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workbench/creatorledger"
)

func TestBiliShareLegacyInteractions(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	b := &biliWorkbench{dir: t.TempDir()}
	ctx := t.Context()
	const mid, work, scope = "104", "BV1DEMO00001", "account-A"
	db, err := openCreatorLedger(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, row := range [][]string{
		{scope, "101", "accepted", "accepted"},
		{scope, "102", "queued", "review"},
		{scope, "103", "pending", "uncertain"},
		{"account-B", "104", "accepted", "accepted"},
	} {
		if _, err = db.ExecContext(ctx, `INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,draft,can_like,can_reply) VALUES(?,?,?,'101','private-comment','private-author',1,1,'old',?,?,'private-draft',1,1)`, row[0], work, row[1], row[2], row[3]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO bili_human_action VALUES(?,?,'101','101','like','manual_unliked','private-human')`, scope, work); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(b.dir, "operations"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(id, val string) {
		t.Helper()
		if e := os.WriteFile(b.operationReceiptPath(id), []byte(val), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("one", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"reply","target":"105","root":"101","state":"unknown","message":"private-draft"}`)
	write("two", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"999","action":"reply","target":"106","state":"accepted"}`)
	write("three", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"like","root":"107","state":"accepted"}`)
	write("four", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"reply","root":"108","state":"accepted"}`)
	write("bad", "{")
	archive := b.receiptArchive(dir, scope, mid)
	live := func() bool { return true }
	if n, e := archive.Merge(ctx, base, "", live); e == nil || n.Added != 0 {
		t.Fatal(n, e)
	}
	h, err := bilicoord.Read(base, mid)
	if err != nil || len(h.Works) != 0 {
		t.Fatal("partial migration", h, err)
	}
	write("bad", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"reply","root":"109","state":"not_submitted"}`)
	preview, e := archive.Merge(ctx, base, "", live)
	if e != nil || preview.Changes != 5 || preview.Pending != 3 || preview.Added != 0 || preview.Version == "" {
		t.Fatal(preview, e)
	}
	if _, err := archive.Merge(ctx, base, preview.Version, func() bool { return false }); err == nil {
		t.Fatal("owner changed")
	}
	write("four", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"reply","root":"108","state":"unknown"}`)
	if _, err := archive.Merge(ctx, base, preview.Version, live); err == nil {
		t.Fatal("changed snapshot accepted")
	}
	if h, e := bilicoord.Read(base, mid); e != nil || len(h.Works) != 0 {
		t.Fatal("unexpected writes", h, e)
	}
	write("four", `{"kind":"video","bvid":"BV1DEMO00001","account_mid":"104","action":"reply","root":"108","state":"accepted"}`)
	if n, e := archive.Merge(ctx, base, preview.Version, live); e != nil || n.Added != 5 {
		t.Fatal(n, e)
	}
	h, err = bilicoord.Read(base, mid)
	if err != nil || len(h.Works[work]) != 5 || h.Get(work, "101").Reply != "accepted" || h.Get(work, "101").Like != "manual_unliked" || h.Get(work, "103").Reply != "uncertain" || h.Get(work, "105").Reply != "uncertain" || h.Get(work, "107").Like != "uncertain" || h.Get(work, "108").Reply != "accepted" {
		t.Fatal(h, err)
	}
	raw, _ := json.Marshal(h)
	if strings.Contains(string(raw), "private-") {
		t.Fatal("private text copied")
	}
	if n, e := archive.Merge(ctx, base, "", live); e != nil || n.Changes != 0 {
		t.Fatal("not idempotent", n, e)
	}
	var draft string
	if db.QueryRow("SELECT draft FROM event WHERE id='102'").Scan(&draft) != nil || draft != "private-draft" {
		t.Fatal("modified draft")
	}
	if _, err = db.Exec("UPDATE event SET reply_state='queued' WHERE id='102'"); err != nil {
		t.Fatal(err)
	}
	event := creatorComment{Work: work, ID: "102"}
	if err = creatorledger.SettleSharedOutcome(ctx, db, scope, "old", event, "reply_state", "accepted"); err != nil {
		t.Fatal(err)
	}
	if err = creatorledger.SettleSharedOutcome(ctx, db, scope, "old", event, "like_state", "manual_unliked"); err != nil {
		t.Fatal(err)
	}
	var like, reply string
	if db.QueryRow("SELECT draft,like_state,reply_state FROM event WHERE id='102'").Scan(&draft, &like, &reply) != nil || draft != "" || like != "manual_unliked" || reply != "accepted" {
		t.Fatal("did not settle prior outcome", like, reply, draft)
	}
}

func TestBiliCoordinateDynamicWrite(t *testing.T) {
	base := t.TempDir()
	const mid, work = "123", "dynamic-9007199254740993"
	posts := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/polymer/web-dynamic/v1/detail":
			return `{"code":0,"data":{"item":{"id_str":"9007199254740993","modules":{"module_author":{"mid":123}},"basic":{"comment_id_str":"700","comment_type":17}}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":101,"oid":700,"type":17,"root":0,"mid":201},"replies":[{"rpid":102,"oid":700,"type":17,"mid":202,"root":101,"parent":101}]}}`
		case "/x/v2/reply/add":
			if r.ParseForm() != nil || r.PostForm.Get("oid") != "700" || r.PostForm.Get("type") != "17" || r.PostForm.Get("parent") != "102" {
				t.Fatal("target mismatch")
			}
			h, e := bilicoord.Read(base, mid)
			if e != nil || h.Get(work, "102").Reply != "uncertain" {
				t.Fatal(h, e)
			}
			posts++
			return `{"code":0,"data":{"rpid":888}}`
		}
		t.Fatal(r.URL.Path)
		return ""
	})
	b.coordinate = videoCoordinator(base)
	in := biliWorkbenchInput{Kind: "dynamic", DynamicID: "9007199254740993", Root: "101", Target: "102", Action: "reply", AccountMID: mid, Message: "synthetic", RequestID: "first"}
	desktop, err := bilicoord.Acquire(base, mid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.execute(t.Context(), in); !errors.Is(err, bilicoord.ErrBusy) {
		t.Fatal("station ignored desktop lock", err)
	}
	desktop.Close()
	out, err := b.execute(t.Context(), in)
	if err != nil || biliMap(out)["state"] != "accepted" || posts != 1 {
		t.Fatal(out, err, posts)
	}
	check := func(dir string) {
		t.Helper()
		lease, e := bilicoord.Acquire(dir, mid)
		if e != nil {
			t.Fatal(e)
		}
		defer lease.Close()
		if lease.Get(work, "102").Reply != "accepted" || lease.Get("BV1DEMO00001", "102").Reply != "" || lease.Get(work, "101").Reply != "" {
			t.Fatal(lease.History)
		}
		if _, e = lease.Reserve(work, "102", "reply", false, 0); e == nil {
			t.Fatal("duplicate reply")
		}
		if _, e = lease.Reserve(work, "101", "like", true, 0); e == nil {
			t.Fatal("dynamic batch")
		}
	}
	check(base)
	archive := b.receiptArchive(t.TempDir(), "scope", mid)
	imported := t.TempDir()
	live := func() bool { return true }
	preview, e := archive.Merge(t.Context(), imported, "", live)
	if e != nil || preview.Changes != 1 {
		t.Fatal(preview, e)
	}
	if _, e = archive.Merge(t.Context(), imported, preview.Version, live); e != nil {
		t.Fatal(e)
	}
	check(imported)
}

func TestBiliCoordinateVideoWrite(t *testing.T) {
	base := t.TempDir()
	const mid, work = "123", "BV1DEMO00001"
	posts := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1DEMO00001","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":101,"oid":42,"type":1,"root":0,"mid":201}}}`
		case "/x/v2/reply/add":
			posts++
			if lease, err := bilicoord.Acquire(base, mid); !errors.Is(err, bilicoord.ErrBusy) {
				if lease != nil {
					lease.Close()
				}
				t.Fatal("parallel app allowed", err)
			}
			h, e := bilicoord.Read(base, mid)
			if e != nil || h.Get(work, "101").Reply != "uncertain" {
				t.Fatal("no reservation", e)
			}
			return `{"code":0,"data":{"rpid":888}}`
		}
		t.Fatal(r.URL.Path)
		return ""
	})
	b.coordinate = videoCoordinator(base)
	in := biliWorkbenchInput{Kind: "video", BVID: work, Root: "101", Action: "reply", AccountMID: mid, Message: "synthetic", RequestID: "one"}
	other, e := bilicoord.Acquire(base, mid)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.execute(t.Context(), in); !errors.Is(e, bilicoord.ErrBusy) {
		t.Fatal("parallel station allowed", e)
	}
	other.Close()
	if out, e := b.execute(t.Context(), in); e != nil || biliMap(out)["state"] != "accepted" {
		t.Fatal(out, e)
	}
	in.RequestID = "second"
	if out, e := b.execute(t.Context(), in); e != nil || biliMap(out)["state"] != "not_submitted" || posts != 1 {
		t.Fatal("duplicate", out, e, posts)
	}
	in.RequestID = "auto"
	in.expectedMID = mid
	if out, err := b.execute(t.Context(), in); err != nil || biliMap(out)["existing_outcome"] != "accepted" || posts != 1 {
		t.Fatal("auto replay", out, err)
	}
	h, e := bilicoord.Read(base, mid)
	if e != nil || h.Get(work, "101").Reply != "accepted" {
		t.Fatal(h, e)
	}
}

func TestBiliObservedActionsAndMissingDeletion(t *testing.T) {
	base := t.TempDir()
	const work = "BV1DEMO00001"
	posts := 0
	action := "1"
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1DEMO00001","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"root":{"rpid":101,"oid":42,"type":1,"root":0,"mid":201,"action":` + action + `,"like":23},"page":{"count":0},"replies":[]}}`
		case "/x/v2/reply/del":
			posts++
			if r.ParseForm() != nil || r.PostForm.Get("rpid") != "101" || r.PostForm.Get("oid") != "42" || r.PostForm.Has("message") {
				t.Fatal("unexpected delete", r.PostForm)
			}
			return `{"code":12006}`
		default:
			t.Fatal("unexpected request", r.URL.Path)
			return ""
		}
	})
	b.coordinate = videoCoordinator(base)
	in := biliWorkbenchInput{Action: "like", Kind: "video", Liked: true, Root: "101", Target: "101", BVID: work, AccountMID: "123", RequestID: "matched-like"}
	for _, liked := range []bool{true, false} {
		if !liked {
			action = "0"
			in.Liked = false
			in.RequestID = "matched-unlike"
		}
		out, err := b.execute(t.Context(), in)
		if err != nil || biliMap(out)["matched"] != true || biliMap(biliMap(out)["result"])["like"] != "23" {
			t.Fatal("live match", out, err)
		}
	}
	in.Action, in.RequestID = "delete", "missing-delete"
	in.afterHumanWrite = func(string) error { t.Fatal("missing target treated as accepted"); return nil }
	for i := range 3 {
		out, err := b.execute(t.Context(), in)
		row := biliMap(out)
		if err != nil || row["state"] != "not_submitted" || row["target_unavailable"] != true || row["cleanup_record"] != nil || posts != 1 {
			t.Fatal("missing target replay", out, err, posts)
		}
		if i == 1 {
			row["state"] = "accepted"
			delete(row, "target_unavailable")
			row["cleanup_record"] = map[string]any{"uid": "201"}
			data, _ := json.Marshal(row)
			if err = os.WriteFile(b.operationReceiptPath(in.RequestID), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	h, err := bilicoord.Read(base, "123")
	if err != nil || h.Get(work, "101").Delete != "" {
		t.Fatal("missing comment recorded as accepted", err)
	}
}

// Exercise both the request journal and the real Windows account lease with
// another process. No browser, credential or platform service is involved.
func TestBiliProcessReplay(t *testing.T) {
	mode := os.Getenv("BILI_SYNTHETIC_WORKER")
	dir := os.Getenv("BILI_SYNTHETIC_ROOT")
	if mode == "" {
		dir = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	job := func(mid, key string) biliplatform.Interaction {
		b := biliWorkbench{dir: dir}
		return biliplatform.Interaction{Path: b.operationReceiptPath(key), MID: mid, RequestID: key, Args: []byte("synthetic"), Action: "reply", Kind: "video", BVID: "BV1DEMO00001", Root: "101", Target: "101",
			Claim: func(work string) (biliplatform.Permit, error) {
				return videoCoordinator(dir)(mid, work, biliWorkbenchInput{Action: "reply", Target: "101"})
			},
			Write: func(func() error) (map[string]any, error) { t.Fatal("duplicate write"); return nil, nil }}
	}
	if mode == "compete" {
		for _, input := range []biliplatform.Interaction{job("104", "one"), job("105", "one"), job("104", "two")} {
			if _, err := input.Execute(ctx); err == nil {
				t.Fatal("competing request admitted")
			}
		}
		return
	}
	if mode == "crash" {
		in := job("106", "crash")
		in.Write = func(before func() error) (map[string]any, error) {
			if err := before(); err != nil {
				t.Fatal(err)
			}
			os.Exit(42)
			return nil, nil
		}
		in.Execute(ctx)
		t.Fatal("did not reach durable checkpoint")
	}
	if mode != "" {
		t.Fatal("unknown helper mode")
	}
	child := func(kind string, code int) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBiliProcessReplay$")
		cmd.Env = append(os.Environ(), "BILI_SYNTHETIC_WORKER="+kind, "BILI_SYNTHETIC_ROOT="+dir)
		output, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
			t.Fatalf("%s: %v %s", kind, err, output)
		}
	}
	in := job("104", "one")
	writes := 0
	in.Write = func(before func() error) (map[string]any, error) {
		child("compete", 0)
		if err := before(); err != nil {
			t.Fatal(err)
		}
		writes++
		return map[string]any{"rpid": "123"}, nil
	}
	for _, request := range []biliplatform.Interaction{in, job("104", "one")} {
		if result, err := request.Execute(ctx); err != nil || result["state"] != "accepted" {
			t.Fatal(result, err)
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
	if _, err := job("105", "one").Execute(ctx); err == nil {
		t.Fatal("cross-account receipt reused")
	}
	child("crash", 42)
	if result, err := job("106", "crash").Execute(ctx); err != nil || result["state"] != "unknown" {
		t.Fatal(result, err)
	}
	retry := job("106", "another")
	retry.Automatic = true
	if result, err := retry.Execute(ctx); err != nil || result["existing_outcome"] != "uncertain" {
		t.Fatal(result, err)
	}
}

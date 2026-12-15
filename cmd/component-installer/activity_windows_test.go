package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/componentactivity"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/workspacefs"
)

func TestTaskStateChecks(t *testing.T) {
	baseDir := t.TempDir()
	base, err := workspacefs.OpenPath(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	c := component{ID: "project-development", Folder: "publictools/project-development", Entrypoint: "Tool.exe", Kind: "tool"}
	state := filepath.Join(baseDir, "data", "main_setting", "authority", "native-project", strings.Repeat("a", 64))
	scope := filepath.Join(state, "component-tasks", c.ID, "changes", "station-"+strings.Repeat("b", 64))
	if err = os.MkdirAll(scope, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(scope, "plugins.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE jobs(plugin TEXT,state TEXT);
 INSERT INTO jobs VALUES ('component/project-development','submitting'),('component/project-development','failed'),('other','pending');`); err != nil {
		t.Fatal(err)
	}
	a, e := activityCheck(base, c, false)
	if !errors.Is(e, busyJobs) || a.unfinished != 1 || a.ledgers != 1 {
		t.Fatal(a, e)
	}
	if e = base.Mkdir("publictools", 0700); e != nil {
		t.Fatal(e)
	}
	if e = switchProgram(nil, baseDir, c, "remove"); !errors.Is(e, busyJobs) {
		t.Fatal(e)
	}
	if _, err = db.Exec(`UPDATE jobs SET state='completed' WHERE state='submitting'`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	a, e = activityCheck(base, c, false)
	if e != nil || a.unfinished != 0 || a.ledgers != 1 {
		t.Fatal(a, e)
	}
	if _, e = os.Stat(filepath.Join(scope, "plugins.sqlite-wal")); !os.IsNotExist(e) {
		t.Fatal("reopened WAL")
	}
	other := filepath.Join(baseDir, "独立目录")
	if err = os.Rename(state, other); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	custom := filepath.Join(external, "main_setting", "authority", "native-project", strings.Repeat("a", 64))
	if err = os.MkdirAll(filepath.Dir(custom), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(other, custom); err != nil {
		t.Fatal(err)
	}
	c.dataRoots = []string{external}
	if a, e = activityCheck(base, c, false); e != nil || a.ledgers != 1 {
		t.Fatal(a, e)
	}
	path := filepath.Join(custom, "component-tasks", c.ID, "changes", "station-"+strings.Repeat("b", 64), "plugins.sqlite")
	extra, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = extra.Exec("UPDATE jobs SET state='pending' WHERE state='completed'"); err != nil {
		t.Fatal(err)
	}
	if err = extra.Close(); err != nil {
		t.Fatal(err)
	}
	if e = switchProgram(nil, baseDir, c, "remove"); !errors.Is(e, busyJobs) {
		t.Fatal(e)
	}
	c.dataRoots = append(c.dataRoots, t.TempDir())
	if _, e = activityCheck(base, c, false); e == nil || errors.Is(e, busyJobs) {
		t.Fatal("unverified directory ignored", e)
	}
	c.dataRoots = nil
	if err = os.Rename(custom, other); err != nil {
		t.Fatal(err)
	}
	c.taskRoot = other
	a, e = activityCheck(base, c, false)
	if !errors.Is(e, busyJobs) || a.ledgers != 1 {
		t.Fatal(a, e)
	}
	c.taskRoot = baseDir
	if _, e = activityCheck(base, c, false); e == nil {
		t.Fatal("missing custom ledger ignored")
	}
}

func TestActivityOwnerCancellation(t *testing.T) {
	base := t.TempDir()
	c := component{ID: "rvc", Kind: "tool", Folder: "publictools/rvc", Entrypoint: "Tool.exe", taskRoot: filepath.Join(base, "test.jobs")}
	job, status, e := ownerjob.Start(c.taskRoot)
	if e != nil {
		t.Fatal(e)
	}
	defer job.Close()
	if err := reviewActivity(base, c, time.Millisecond, nil); !errors.Is(err, busyJobs) {
		t.Fatal(err)
	}
	answers := []string{"C", status.ID, "Y", ""}
	if err := reviewActivity(base, c, 0, func(string) string { v := answers[0]; answers = answers[1:]; return v }); err == nil {
		t.Fatal("continued while cancelling")
	}
	s, e := job.Finish("", func() error { t.Fatal("published cancelled job"); return nil })
	if e != nil || s.State != "cancelled" {
		t.Fatal(s, e)
	}
	if err := reviewActivity(base, c, 0, nil); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledRequirements(t *testing.T) {
	app := component{ID: "app", Dependencies: []json.RawMessage{json.RawMessage(`{"id":"demo","version":"^1.0.0"}`)}}
	dep := component{ID: "demo", Version: "1.1.0"}
	if err := checkRequired([]component{app, dep}, nil); err != nil {
		t.Fatal(err)
	}
	one := []component{app}
	item := found{declaration: declaration{ID: dep.ID, Version: dep.Version}, kind: "tool", path: filepath.Join("publictools", dep.ID)}
	if err := checkRequired(one, []found{item}); err != nil {
		t.Fatal(err)
	}
	if checkRequired(one, nil) == nil || checkRequired(one, []found{item, item}) == nil {
		t.Fatal("missing or duplicate accepted")
	}
	item.path = "external"
	if checkRequired(one, []found{item}) == nil {
		t.Fatal("misplaced version accepted")
	}
	item.external = true
	if err := checkRequired(one, []found{item}); err != nil {
		t.Fatal(err)
	}
	item.disabled = true
	if checkRequired(one, []found{item}) == nil {
		t.Fatal("disabled version accepted")
	}
}

func TestVersionImpact(t *testing.T) {
	rows := []found{{path: "外部登记 app", declaration: declaration{ID: "app", Required: []json.RawMessage{json.RawMessage(`{"id":"demo","version":"^1.0.0"}`)}}}}
	if checkVersionImpact(rows, "demo", "1.2.0") != nil || checkVersionImpact(rows, "demo", "2.0.0") == nil {
		t.Fatal("required range ignored")
	}
	rows[0].Optional, rows[0].Required = rows[0].Required, nil
	if checkVersionImpact(rows, "demo", "2.0.0") != nil {
		t.Fatal("optional requirement blocked switch")
	}
}

func TestServiceSwitchBarrier(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	base := t.TempDir()
	for _, id := range []string{"external-tools", "comfyui", "yue"} {
		t.Run(id, func(t *testing.T) {
			c := component{ID: id, Kind: "tool", Folder: "publictools/" + id, Entrypoint: "Tool.exe"}
			dir := filepath.Join(base, c.Folder)
			if e := os.MkdirAll(dir, 0700); e != nil {
				t.Fatal(e)
			}
			done, e := componentactivity.Reserve(dir, "binding", strings.Repeat("a", 24), func() error { return nil })
			if e != nil {
				t.Fatal(e)
			}
			ids, e := componentactivity.Tickets(dir)
			if e != nil || len(ids) != 1 || ids[0][:24] != strings.Repeat("a", 24) {
				t.Fatal(ids, e)
			}
			if componentactivity.Archive(dir, ids[0]) == nil {
				t.Fatal("archived live request")
			}
			done()
			for _, action := range []string{"remove", "rollback", "update"} {
				if e = switchProgram(nil, base, c, action); !errors.Is(e, busyJobs) {
					t.Fatal(action, e)
				}
			}
			if e = componentactivity.Archive(dir, "../invalid"); e == nil {
				t.Fatal("accepted invalid id")
			}
			answers := []string{"v", ids[0], "已核实结束"}
			if e = reviewActivity(base, c, 0, func(string) string { v := answers[0]; answers = answers[1:]; return v }); e != nil {
				t.Fatal(e)
			}
			release, e := componentactivity.Lock(dir)
			if e != nil {
				t.Fatal(e)
			}
			e = componentactivity.RestorePending(dir, "binding", strings.Repeat("a", 24))
			release()
			if e != nil {
				t.Fatal(e)
			}
			if n, e := componentactivity.Pending(dir); n != 0 || e != nil {
				t.Fatal(n, e)
			}
		})
	}
}

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"wechat-bot/internal/componentactivity"
	"wechat-bot/internal/componentrefs"

	_ "modernc.org/sqlite"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/workspacefs"
)

var (
	busyProcess    = errors.New("程序占用")
	busyJobs       = errors.New("仍有未结束或结果待核对的任务")
	jobName        = regexp.MustCompile(`^[0-9a-f]{32}$`)
	projectSession = regexp.MustCompile(`^[0-9a-f]{64}$`)
	projectCaller  = regexp.MustCompile(`^(local-owner|(station|bilibili|douyin|wechat)-[0-9a-f]{64})$`)
)

type activity struct {
	serviceDir          string
	tickets             []string
	ledgers, unfinished int
	ownerJobs           []ownerjob.Status
	jobDirs             map[string]os.FileInfo
}

// Limit reads to known ledgers and aggregate state. Never query record,
// messages, credentials, arguments or task results. Closed databases are
// opened immutable so a check cannot create a new WAL or shared memory file.
func (a *activity) ledger(root *os.Root, id string) error {
	const name = "plugins.sqlite"
	f, err := regular(root, name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	wal, shm := false, false
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		side, e := regular(root, name+suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		defer side.Close()
		st, e := side.Stat()
		if e != nil {
			return e
		}
		switch suffix {
		case "-wal":
			wal = st.Size() > 0
		case "-shm":
			shm = st.Size() > 0
		case "-journal":
			if st.Size() > 0 {
				return errors.New("任务账本正在恢复")
			}
		}
	}
	if wal && !shm {
		return errors.New("任务账本尚未合并，请先用原程序核对")
	}
	path := filepath.ToSlash(filepath.Join(root.Name(), name))
	uri := url.URL{Scheme: "file", Path: "/" + path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)&_pragma=busy_timeout(1500)"}
	if !wal {
		uri.RawQuery += "&immutable=1"
	}
	db, e := sql.Open("sqlite", uri.String())
	if e != nil {
		return e
	}
	defer db.Close()
	var table string
	if e = db.QueryRow("SELECT type FROM sqlite_schema WHERE name='jobs'").Scan(&table); e != nil || table != "table" {
		return errors.New("任务账本结构不兼容")
	}
	var n int
	e = db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE plugin IN (?,?,?) AND (state IS NULL OR state NOT IN ('completed','failed','cancelled'))`, id, "component/"+id, "application/"+id).Scan(&n)
	if e != nil {
		return errors.New("无法核对任务状态")
	}
	if !wal {
		if st, e := root.Lstat(name + "-wal"); e == nil && st.Size() > 0 || e != nil && !os.IsNotExist(e) {
			return errors.New("任务账本发生变化，请重新检查")
		}
	}
	a.ledgers++
	a.unfinished += n
	return nil
}

func visitDirs(root *os.Root, rel string, match func(string) bool, visit func(*os.Root) error) error {
	dir, e := workspacefs.OpenExistingDirectory(root, filepath.FromSlash(rel))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	defer dir.Close()
	if match == nil {
		return visit(dir)
	}
	list, e := entries(dir)
	if e != nil {
		return e
	}
	for _, item := range list {
		if !match(item.Name()) {
			continue
		}
		sub, e := workspacefs.OpenExistingDirectory(dir, item.Name())
		if e != nil {
			return e
		}
		e = visit(sub)
		sub.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func (a *activity) projectRoot(root *os.Root) error {
	return visitDirs(root, "component-tasks/project-development", nil, func(tasks *os.Root) error {
		if e := a.ledger(tasks, "project-development"); e != nil {
			return e
		}
		return visitDirs(tasks, "changes", projectCaller.MatchString, func(dir *os.Root) error { return a.ledger(dir, "project-development") })
	})
}

func (a *activity) ownerRoot(root *os.Root) error {
	return visitDirs(root, ".", jobName.MatchString, func(job *os.Root) error {
		var s ownerjob.Status
		if _, err := decodeManifest(job, "status.json", &s); err != nil || s.ID != filepath.Base(filepath.Clean(job.Name())) {
			return errors.New("无法核对本机任务编号")
		}
		switch s.State {
		case "running", "cancelling":
			st, err := job.Stat(".")
			if err != nil {
				return err
			}
			if a.jobDirs == nil {
				a.jobDirs = map[string]os.FileInfo{}
			}
			a.jobDirs[s.ID] = st
			a.ownerJobs = append(a.ownerJobs, s)
			a.unfinished++
		case "completed", "failed", "cancelled", "interrupted":
		default:
			return errors.New("本机任务状态未知")
		}
		a.ledgers++
		return nil
	})
}

func (a *activity) stationData(root *os.Root, id string) error {
	for _, dir := range []string{"publictools/catalog", "project-tools/catalog"} {
		if err := visitDirs(root, dir, nil, func(d *os.Root) error { return a.ledger(d, id) }); err != nil {
			return err
		}
	}
	if id == "project-development" {
		for _, path := range []string{"main_setting/authority/native-project", "authority/native-project", "native-project"} {
			if err := visitDirs(root, path, projectSession.MatchString, a.projectRoot); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *activity) collect(base *os.Root, c component) error {
	ledger := func(d *os.Root) error { return a.ledger(d, c.ID) }
	if err := visitDirs(base, "data", nil, func(root *os.Root) error { return a.stationData(root, c.ID) }); err != nil {
		return err
	}
	defaultLedgers := a.ledgers
	for _, path := range c.dataRoots {
		if strings.EqualFold(filepath.Clean(path), filepath.Join(base.Name(), "data")) && defaultLedgers > 0 {
			continue
		}
		root, err := workspacefs.OpenPath(path)
		if err != nil {
			return errors.New("无法打开指定的工作站数据目录，请核对位置和权限")
		}
		before := a.ledgers
		err = a.stationData(root, c.ID)
		root.Close()
		if err != nil {
			return err
		}
		if before == a.ledgers {
			return errors.New("指定的工作站数据目录没有可核对的账本，请确认所选目录包含 publictools、project-tools 或项目授权数据")
		}
	}
	switch c.ID {
	case "bilibili", "douyin":
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		root, err := workspacefs.OpenPath(filepath.Clean(cache))
		if err == nil {
			defer root.Close()
			account := projectSession.MatchString
			if c.ID == "bilibili" {
				account = regexp.MustCompile(`^[1-9][0-9]*$`).MatchString
			}
			if err = visitDirs(root, filepath.Join("AgentHome", "Workbenches", c.ID, "Library", "Publications"), account, ledger); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if c.taskRoot == "" {
		return nil
	}
	dir, e := workspacefs.OpenPath(c.taskRoot)
	if e != nil {
		return errors.New("请选择已有的普通任务数据目录")
	}
	defer dir.Close()
	before := a.ledgers
	switch c.ID {
	case "project-development":
		if e = a.projectRoot(dir); e != nil {
			return e
		}
	case "station-speech", "rvc":
		if !strings.HasSuffix(strings.ToLower(filepath.Base(c.taskRoot)), ".jobs") {
			return errors.New("请选择配置文件旁边的 .jobs 目录")
		}
		return a.ownerRoot(dir)
	default:
		if e = ledger(dir); e != nil {
			return e
		}
	}
	if before == a.ledgers {
		return errors.New("指定目录没有对应的任务账本，请核对位置")
	}
	return nil
}

func activityCheck(base *os.Root, c component, report bool) (activity, error) {
	var a activity
	if componentactivity.Supported(c.ID) {
		a.serviceDir = filepath.Join(base.Name(), filepath.FromSlash(c.Folder))
		group, err := workspacefs.OpenExistingDirectory(base, "publictools")
		if err == nil {
			refs, e := componentrefs.Load(group)
			group.Close()
			if e != nil {
				return a, e
			}
			if path := refs[c.ID].Directory; path != "" {
				a.serviceDir = path
			}
		} else if !os.IsNotExist(err) {
			return a, err
		}
		tickets, e := componentactivity.Tickets(a.serviceDir)
		a.tickets = tickets
		n := len(tickets)
		if e != nil {
			return a, e
		}
		a.unfinished += n
		if n > 0 && report {
			fmt.Printf("原服务有 %d 个任务待核对，请用原授权查询至结束。取消请求仍需核对最终状态。\n", n)
			for _, id := range tickets {
				fmt.Println("本机任务", id[:24], "切换检查编号", id)
			}
		}
	}
	if err := a.collect(base, c); err != nil {
		return a, fmt.Errorf("任务状态无法核实，暂缓切换。%w", err)
	}
	if report {
		fmt.Printf("%s 已核对 %d 个本机账本或任务记录，%d 项未结束或待核对。\n", c.ID, a.ledgers, a.unfinished)
		for _, j := range a.ownerJobs {
			fmt.Println("  本机任务", j.ID, j.State)
		}
		fmt.Println("检查范围限本机已知位置和指定目录。其他目录、外部服务及平台队列请在原程序核对。")
	}
	if a.unfinished > 0 {
		return a, busyJobs
	}
	return a, checkIdle(base.Name(), filepath.FromSlash(c.Folder), c.Entrypoint)
}

func (a *activity) cancelLocal(path, id string) (ownerjob.Status, error) {
	var zero ownerjob.Status
	if !jobName.MatchString(id) || a.jobDirs[id] == nil {
		return zero, errors.New("未找到所选任务，未取消")
	}
	root, err := workspacefs.OpenPath(path)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	dir, err := workspacefs.OpenExistingDirectory(root, id)
	if err != nil {
		return zero, err
	}
	defer dir.Close()
	if st, err := dir.Stat("."); err != nil || !os.SameFile(st, a.jobDirs[id]) {
		return zero, errors.New("任务目录已变动，请重新检查")
	}
	for _, file := range []string{"status.json", "worker", "decision"} {
		st, e := dir.Lstat(file)
		if file != "status.json" && os.IsNotExist(e) {
			continue
		}
		if e != nil || link(st) || !st.Mode().IsRegular() {
			return zero, errors.New("无法核对任务文件，未取消")
		}
	}
	return ownerjob.Control(root.Name(), id, true)
}

func reviewActivity(dest string, c component, wait time.Duration, ask func(string) string) error {
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return err
	}
	defer base.Close()
	for {
		a, e := activityCheck(base, c, true)
		if e == nil {
			return nil
		}
		if !errors.Is(e, busyJobs) && !errors.Is(e, busyProcess) {
			return e
		}
		if wait == 0 && ask == nil {
			return e
		}
		fmt.Println(e)
		if wait > 0 {
			deadline := time.Now().Add(wait)
			for time.Now().Before(deadline) {
				time.Sleep(min(time.Second, time.Until(deadline)))
				_, e = activityCheck(base, c, false)
				if e == nil {
					fmt.Println("本机检查通过")
					return nil
				}
				if !errors.Is(e, busyJobs) && !errors.Is(e, busyProcess) {
					return e
				}
			}
			return fmt.Errorf("等待结束，请稍后重试。%w", e)
		}
		prompt := "在原程序等待或取消任务并退出后输入 R 复查，W 自动等待，回车稍后再做"
		if len(a.ownerJobs) > 0 {
			prompt += "，C 请求取消指定本机任务"
		}
		if len(a.tickets) > 0 {
			prompt += "，V 归档已在原服务确认结束的检查记录"
		}
		switch strings.ToLower(ask(prompt + " ")) {
		case "v":
			if len(a.tickets) == 0 {
				return busyJobs
			}
			id := ask("请核对原应用与服务后，输入完整切换检查编号 ")
			if !slices.Contains(a.tickets, id) {
				return errors.New("未找到对应检查记录")
			}
			if ask("只归档这条切换检查记录，保留原任务与回执。确认原服务任务已结束请输入 已核实结束 ") != "已核实结束" {
				return busyJobs
			}
			if err := componentactivity.Archive(a.serviceDir, id); err != nil {
				return err
			}
			continue
		case "r":
			continue
		case "w":
			wait = 30 * time.Second
		case "c":
			if len(a.ownerJobs) == 0 {
				return errors.New("请在原程序中取消任务")
			}
			id := ask("输入列表中要取消的完整本机任务编号 ")
			if a.jobDirs[id] == nil {
				return errors.New("未找到所选任务，未取消")
			}
			if !strings.EqualFold(ask("取消 "+id+"？输入 Y 确认 "), "y") {
				continue
			}
			s, e := a.cancelLocal(c.taskRoot, id)
			if e != nil {
				return e
			}
			fmt.Println("当前状态", s.State, "，以最终回执为准")
		default:
			return errors.New("已暂缓，程序和任务未切换")
		}
	}
}

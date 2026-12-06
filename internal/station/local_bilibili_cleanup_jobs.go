package station

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
)

const biliCleanupJobURL = "/api/local/apps/bilibili/space-cleanup"
const biliCleanupJobInterval = 5 * time.Second

var errBiliCleanupJobStopped = errors.New("空间清理已暂停或中断")

type biliCleanupJobPage struct {
	Work, Root string
	Number     int
}

type biliCleanupJobComment struct {
	Work, Root, ID, UID string
	Protected           bool
}

type biliCleanupJobAuthor struct {
	UID      string `json:"uid"`
	Name     string `json:"name"`
	Relation string `json:"relation"`
	Receipt  string `json:"receipt,omitempty"`
	Block    string `json:"block,omitempty"`
	Matched  bool   `json:"matched,omitempty"`
}

type biliCleanupJob struct {
	ID, Account, Status, Phase, Reason, Filter          string
	BlockAfter, Verifying                               bool
	RetryAt                                             time.Time
	Works                                               []string
	Pages                                               []biliCleanupJobPage
	Comments                                            []biliCleanupJobComment
	Seen                                                map[string]bool
	Authors                                             map[string]*biliCleanupJobAuthor
	AcceptedDeletes                                     map[string]bool
	CatalogPage, Cursor, Deleted, Closed, Missing, Held int
}

type biliCleanupJobs struct {
	mu      sync.Mutex
	busy    string
	saveErr string
}

func (c *creatorAutomation) cleanupJobPath(scope string) string {
	return filepath.Join(stationApplicationsDir(c.chat.home.dataDir), "creator-workbench", "space-cleanup", scope+".json")
}

func readBiliCleanupJob(path string) (*biliCleanupJob, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var job biliCleanupJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

func saveBiliCleanupJob(path string, job *biliCleanupJob) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(path, raw)
}

func newBiliCleanupJob(id, account, filter string, works []string, block bool) *biliCleanupJob {
	job := &biliCleanupJob{ID: id, Account: account, Status: "running", Filter: filter,
		BlockAfter: block && filter == "", Works: works, Authors: make(map[string]*biliCleanupJobAuthor),
		AcceptedDeletes: make(map[string]bool)}
	job.startScan(false)
	return job
}

func (j *biliCleanupJob) startScan(verify bool) {
	j.Phase, j.Verifying = "scan", verify
	j.Pages = make([]biliCleanupJobPage, 0, len(j.Works))
	for _, work := range j.Works {
		j.Pages = append(j.Pages, biliCleanupJobPage{Work: work, Number: 1})
	}
	j.Seen = make(map[string]bool)
	j.Comments = nil
	j.Cursor, j.Closed, j.Missing, j.Held = 0, 0, 0, 0
	// Keep author identities and receipts from earlier passes. Refresh the
	// relationships that may still prevent the final block.
	for _, a := range j.Authors {
		if a.Relation == "unknown" || a.Relation == "blocked" {
			a.Relation = ""
		}
	}
}

func (j *biliCleanupJob) progress() map[string]any {
	remainingWorks := make(map[string]bool)
	for _, page := range j.Pages {
		remainingWorks[page.Work] = true
	}
	type authorStatus struct {
		UID   string `json:"uid"`
		Name  string `json:"name"`
		Block string `json:"block,omitempty"`
	}
	authors := make([]authorStatus, 0)
	for _, author := range j.Authors {
		if author.Matched || author.Relation == "blocked" || author.Relation == "selected" || author.Receipt != "" {
			authors = append(authors, authorStatus{author.UID, author.Name, author.Block})
		}
	}
	slices.SortFunc(authors, func(a, b authorStatus) int {
		if a.UID < b.UID {
			return -1
		}
		if a.UID > b.UID {
			return 1
		}
		return 0
	})
	return map[string]any{"id": j.ID, "status": j.Status, "phase": j.Phase, "reason": j.Reason,
		"read_works": len(j.Works) - len(remainingWorks), "total_works": len(j.Works), "scanned": len(j.Seen),
		"closed": j.Closed, "missing": j.Missing, "held": j.Held, "deleted": j.Deleted, "authors": authors, "retry_at": j.RetryAt,
		"block_after": j.BlockAfter, "verifying": j.Verifying, "observed_authors": len(j.Authors)}
}

func (c *creatorAutomation) biliCleanupJobRoutes(owner *websession.Store, mux *http.ServeMux) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		a, err := c.localBiliRoundAccount(r.Context())
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		var input struct {
			Action  string   `json:"action"`
			Account string   `json:"account_mid"`
			ID      string   `json:"id"`
			Works   []string `json:"works"`
			Filter  string   `json:"uid"`
			Block   *bool    `json:"block_after"`
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if !websession.Decode(w, r, &input) {
				return
			}
			if input.Account != a.ID {
				websession.Fail(w, http.StatusConflict, "B 站账号已变化，请重新打开空间清理")
				return
			}
		}
		jobs := &c.biliCleanupJobs
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		path := c.cleanupJobPath(a.Scope)
		job, err := readBiliCleanupJob(path)
		if err != nil {
			websession.Fail(w, http.StatusServiceUnavailable, "空间清理进度暂不可读")
			return
		}
		if r.Method == http.MethodPost {
			switch input.Action {
			case "start":
				if job != nil && job.ID == input.ID {
					websession.Respond(w, http.StatusOK, job.progress())
					return
				}
				if job != nil && (job.Status != "completed" && job.Status != "cancelled" || jobs.busy == job.ID) {
					websession.Fail(w, http.StatusConflict, "已有空间清理任务，请继续或中断该任务")
					return
				}
				if !biliRequestID.MatchString(input.ID) || len(input.Works) == 0 ||
					input.Filter != "" && (!biliInteger.MatchString(input.Filter) || len(input.Filter) > 20 || input.Filter == a.ID) {
					websession.Fail(w, http.StatusBadRequest, "清理范围或作者 UID 无效")
					return
				}
				works := make([]string, 0, len(input.Works))
				seen := make(map[string]bool, len(input.Works))
				for _, work := range input.Works {
					if !validCreatorWorkID("bilibili", work) {
						websession.Fail(w, http.StatusBadRequest, "清理作品编号无效")
						return
					}
					if !seen[work] {
						works = append(works, work)
						seen[work] = true
					}
				}
				if job != nil {
					archive := filepath.Join(filepath.Dir(path), "history", a.Scope+"-"+job.ID+".json")
					if err := saveBiliCleanupJob(archive, job); err != nil {
						websession.Fail(w, http.StatusServiceUnavailable, "上次的清理进度暂无法归档")
						return
					}
				}
				job = newBiliCleanupJob(input.ID, a.ID, input.Filter, works, input.Block == nil || *input.Block)
				if job.BlockAfter {
					// Blocking can hide an author's comments on other works. Take the full
					// public catalog directly from B 站, independently of the UI selection.
					job.Phase, job.CatalogPage = "catalog", 1
					job.Works, job.Pages = nil, nil
				}
			case "pause", "resume", "cancel":
				if job == nil || job.ID != input.ID || job.Status == "completed" || job.Status == "cancelled" {
					websession.Fail(w, http.StatusConflict, "任务已变化或结束，请刷新清理进度")
					return
				}
				switch input.Action {
				case "pause":
					job.Status, job.Reason = "paused", "已暂停，当前请求的结果仍会保存。"
				case "resume":
					if jobs.busy == job.ID {
						websession.Fail(w, http.StatusConflict, "当前请求正在收尾，请稍后继续")
						return
					}
					if job.Status == "review" {
						job.startScan(true)
					}
					job.Status, job.Reason = "running", ""
					if pause, active := c.chat.home.biliWorkbench.platformBackoff(time.Now()); active {
						job.Status, job.Reason, job.RetryAt = "cooldown", pause.Error(), pause.Until
					}
				case "cancel":
					job.Status, job.Reason = "cancelled", "已中断，已核实作者和清理结果已保存。"
				}
			default:
				websession.Fail(w, http.StatusBadRequest, "未知空间清理任务操作")
				return
			}
			if err := saveBiliCleanupJob(path, job); err != nil {
				websession.Fail(w, http.StatusServiceUnavailable, "空间清理进度暂无法保存")
				return
			}
			jobs.saveErr = ""
		}
		if job == nil {
			websession.Respond(w, http.StatusOK, map[string]any{"status": "none"})
			return
		}
		out := job.progress()
		out["finishing"] = jobs.busy == job.ID && job.Status != "running"
		if jobs.saveErr == job.ID {
			out["status"], out["reason"] = "paused", "进度暂无法保存，继续后将核对上次请求。"
		}
		websession.Respond(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET "+biliCleanupJobURL, handle)
	mux.HandleFunc("POST "+biliCleanupJobURL, handle)
}

func (c *creatorAutomation) runBiliCleanupJobs(ctx context.Context) {
	ticker := time.NewTicker(biliCleanupJobInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.stepBiliCleanupJob(ctx)
		}
	}
}

func (c *creatorAutomation) stepBiliCleanupJob(ctx context.Context) {
	b := c.chat.home.biliWorkbench
	if b == nil || b.savedSession().Cookie == "" {
		return
	}
	requestCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	a, err := c.localBiliRoundAccount(requestCtx)
	if err != nil {
		return
	}
	jobs := &c.biliCleanupJobs
	path := c.cleanupJobPath(a.Scope)
	jobs.mu.Lock()
	job, err := readBiliCleanupJob(path)
	if err != nil || job == nil || job.Status != "running" && job.Status != "cooldown" ||
		jobs.busy != "" || jobs.saveErr == job.ID || time.Now().Before(job.RetryAt) {
		jobs.mu.Unlock()
		return
	}
	if !b.mu.TryLock() {
		jobs.mu.Unlock()
		return
	}
	jobs.busy = job.ID
	jobs.mu.Unlock()

	// Check the durable command immediately before either destructive write.
	// The server owner and B 站 account are also checked by the existing APIs.
	allowWrite := func() error {
		if err := requestCtx.Err(); err != nil {
			return err
		}
		owner, err := c.chat.home.applicationOwner()
		if err != nil || owner.ID != a.Owner || owner.FishID != a.Fish {
			return errBiliCleanupJobStopped
		}
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		current, err := readBiliCleanupJob(path)
		if err != nil || current == nil || current.ID != job.ID ||
			(current.Status != "running" && current.Status != "cooldown") {
			return errBiliCleanupJobStopped
		}
		return nil
	}
	job.Status, job.Reason, job.RetryAt = "running", "", time.Time{}
	if pause, active := b.platformBackoff(time.Now()); active {
		err = pause
	} else {
		err = c.advanceBiliCleanupJob(requestCtx, b, a, job, allowWrite)
	}
	if err != nil && !errors.Is(err, errBiliCleanupJobStopped) && ctx.Err() == nil {
		if pause, active := b.platformBackoff(time.Now()); active {
			job.Status, job.Reason, job.RetryAt = "cooldown", pause.Error(), pause.Until
		} else {
			job.Status, job.Reason = "paused", err.Error()
		}
	}
	b.mu.Unlock()

	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	jobs.busy = ""
	current, err := readBiliCleanupJob(path)
	if err != nil || current == nil || current.ID != job.ID {
		return
	}
	if current.Status == "paused" || current.Status == "cancelled" {
		job.Status, job.Reason = current.Status, current.Reason
	}
	if err := saveBiliCleanupJob(path, job); err != nil {
		jobs.saveErr = job.ID
	}
}

func (c *creatorAutomation) advanceBiliCleanupJob(ctx context.Context, b *biliWorkbench, a creatorPlatformAccount, job *biliCleanupJob, allowWrite func() error) error {
	switch job.Phase {
	case "catalog":
		out, err := b.execute(ctx, biliWorkbenchInput{Action: "works", Kind: "video", AccountMID: a.ID,
			Page: job.CatalogPage, PageSize: 50})
		if err != nil {
			return err
		}
		return job.acceptCatalog(biliMap(out))
	case "scan":
		if len(job.Pages) == 0 {
			job.Phase = "relations"
			return nil
		}
		page := job.Pages[0]
		action := "comments"
		if page.Root != "" {
			action = "thread"
		}
		out, err := b.execute(ctx, biliWorkbenchInput{Action: action, Kind: "video", AccountMID: a.ID,
			BVID: page.Work, Root: page.Root, Page: page.Number, PageSize: biliCommentPageSize, Sort: "time"})
		if err != nil {
			return err
		}
		return job.acceptPage(page, biliMap(out))
	case "relations":
		return job.classify(ctx, b, a)
	case "delete":
		return c.deleteBiliCleanupJobComment(ctx, b, a, job, allowWrite)
	case "block":
		return c.blockBiliCleanupJobAuthor(ctx, b, a, job, allowWrite)
	default:
		return errors.New("空间清理阶段无法识别")
	}
}

func (j *biliCleanupJob) acceptCatalog(out map[string]any) error {
	items, ok := out["items"].([]biliWorkItem)
	if !ok {
		return errors.New("B 站公开作品列表格式无效")
	}
	seen := make(map[string]bool, len(j.Works))
	for _, work := range j.Works {
		seen[work] = true
	}
	before := len(j.Works)
	for _, item := range items {
		if validCreatorWorkID("bilibili", item.ID) && !seen[item.ID] {
			seen[item.ID] = true
			j.Works = append(j.Works, item.ID)
		}
	}
	if out["has_more"] == true {
		if len(j.Works) == before {
			return errors.New("B 站未返回新的公开作品分页")
		}
		j.CatalogPage++
		return nil
	}
	j.startScan(false)
	return nil
}

func (j *biliCleanupJob) acceptPage(page biliCleanupJobPage, out map[string]any) error {
	if warning := biliString(out["thread_warning"]); warning != "" {
		return errors.New(warning)
	}
	if out["comments_closed"] == true {
		j.Closed++
		j.Pages = j.Pages[1:]
		return nil
	}
	rows, ok := out["replies"].([]any)
	if !ok && out["replies"] != nil {
		return errors.New("B 站评论列表格式无效")
	}
	total, countErr := strconv.Atoi(biliString(biliMap(out["page"])["count"]))
	if countErr == nil && len(rows) == 0 && (page.Number-1)*biliCommentPageSize < total {
		return errors.New("评论总数与本页结果不一致，已保留当前位置")
	}
	more := len(rows) > 0 && ((countErr == nil && page.Number*biliCommentPageSize < total) ||
		(countErr != nil && len(rows) >= biliCommentPageSize))
	before := len(j.Seen)
	var children []biliCleanupJobPage
	for _, raw := range rows {
		row := biliMap(raw)
		id := biliCommentID(row, "rpid")
		root := page.Root
		if root == "" {
			root = id
		}
		if !biliInteger.MatchString(id) {
			j.Missing++
			continue
		}
		inline, _ := row["replies"].([]any)
		count, _ := strconv.Atoi(biliString(row["rcount"]))
		protected := page.Root == "" && (count > 0 || len(inline) > 0)
		if !j.rememberComment(page.Work, root, row, protected) || !protected {
			continue
		}
		ids := make(map[string]bool)
		for _, rawChild := range inline {
			child := biliMap(rawChild)
			if childID := biliCommentID(child, "rpid"); biliInteger.MatchString(childID) {
				ids[childID] = true
			}
		}
		if count > 0 && len(ids) >= count {
			for _, child := range inline {
				j.rememberComment(page.Work, root, biliMap(child), false)
			}
		} else {
			children = append(children, biliCleanupJobPage{Work: page.Work, Root: root, Number: 1})
		}
	}
	if more && len(j.Seen) == before {
		return errors.New("B 站评论分页未前进，已保留当前位置")
	}
	if more {
		page.Number++
		children = append(children, page)
	}
	j.Pages = append(children, j.Pages[1:]...)
	return nil
}

func (j *biliCleanupJob) rememberComment(work, root string, row map[string]any, protected bool) bool {
	id := biliCommentID(row, "rpid")
	key := work + "/" + id
	if !biliInteger.MatchString(id) || j.Seen[key] {
		return false
	}
	j.Seen[key] = true
	uid := biliCommentAuthor(row)
	if !biliInteger.MatchString(uid) {
		j.Missing++
		return true
	}
	if uid == j.Account || j.Filter != "" && uid != j.Filter {
		return true
	}
	name := biliString(biliMap(row["member"])["uname"])
	if j.Authors[uid] == nil {
		j.Authors[uid] = &biliCleanupJobAuthor{UID: uid, Name: name}
	} else if name != "" {
		j.Authors[uid].Name = name
	}
	j.Comments = append(j.Comments, biliCleanupJobComment{Work: work, Root: root, ID: id, UID: uid, Protected: protected})
	return true
}

func (j *biliCleanupJob) classify(ctx context.Context, b *biliWorkbench, a creatorPlatformAccount) error {
	var batch []string
	seen := make(map[string]bool)
	for _, row := range j.Comments {
		author := j.Authors[row.UID]
		if j.Filter != "" {
			author.Relation = "selected"
		}
		if author.Relation == "" && !seen[row.UID] {
			seen[row.UID] = true
			batch = append(batch, row.UID)
			if len(batch) == 5 {
				break
			}
		}
	}
	if len(batch) == 0 {
		j.Phase, j.Cursor = "delete", 0
		return nil
	}
	result, err := b.execute(ctx, biliWorkbenchInput{Action: "cleanup-check", AccountMID: a.ID, CleanupAuthors: batch})
	if err != nil {
		return err
	}
	data := biliMap(result)
	relations, _ := data["relations"].(map[string]string)
	for _, uid := range batch {
		if relation := relations[uid]; relation != "" {
			author := j.Authors[uid]
			author.Relation = relation
			author.Matched = author.Matched || relation == "blocked"
		}
	}
	if warning := biliString(data["warning"]); warning != "" {
		return errors.New(warning)
	}
	if len(relations) != len(batch) {
		return errors.New("B 站未返回完整的关系核对结果")
	}
	return nil
}

func (c *creatorAutomation) deleteBiliCleanupJobComment(ctx context.Context, b *biliWorkbench, a creatorPlatformAccount, j *biliCleanupJob, allowWrite func() error) error {
	for j.Cursor < len(j.Comments) {
		row := j.Comments[j.Cursor]
		author := j.Authors[row.UID]
		if author.Relation == "unknown" || row.Protected && (author.Relation == "blocked" || author.Relation == "selected") {
			j.Held++
		}
		if row.Protected || author.Relation != "blocked" && author.Relation != "selected" {
			j.Cursor++
			continue
		}
		key := row.Work + "/" + row.ID
		if j.AcceptedDeletes[key] {
			// An acknowledged deletion must also disappear from the live listing.
			j.Held++
			j.Cursor++
			continue
		}
		if j.Verifying {
			// A fresh complete pass must find no remaining targets before blocking.
			j.Verifying = false
		}
		in := biliWorkbenchInput{Action: "delete", Kind: "video", AccountMID: a.ID, BVID: row.Work,
			Root: row.Root, Target: row.ID, CleanupAuthor: row.UID, CleanupByUID: j.Filter != "",
			RequestID: localCheckpointKey("bili-cleanup-job-delete-v1", j.ID, row.Work, row.ID), beforeWrite: allowWrite}
		result, err := b.execute(ctx, in)
		if err != nil {
			return err
		}
		receipt := biliMap(result)
		switch {
		case receipt["state"] == "accepted":
			if biliMap(receipt["result"])["already_deleted"] != true {
				saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
				db, err := openCreatorLedger(saveCtx, c.chat.home.dataDir)
				if err == nil {
					err = recordBiliCleanup(saveCtx, db, a.Scope, in, receipt)
					db.Close()
				}
				cancel()
				if err != nil {
					return err
				}
				author.Receipt = in.RequestID
				if j.AcceptedDeletes == nil {
					j.AcceptedDeletes = make(map[string]bool)
				}
				j.AcceptedDeletes[key] = true
				j.Deleted++
			}
		case receipt["target_unavailable"] == true:
			// An independently removed comment does not authorize a block.
		case receipt["cleanup_skipped"] == true || receipt["comments_closed"] == true || receipt["state"] == "unknown":
			j.Held++
		default:
			reason := biliString(receipt["error"])
			if reason == "" {
				reason = "删除回执未能核对"
			}
			return errors.New(reason)
		}
		j.Cursor++
		return nil
	}
	if j.Closed+j.Missing+j.Held > 0 {
		j.Status = "review"
		j.Reason = fmt.Sprintf("清理范围仍有 %d 处不可读、%d 条作者不明、%d 条待核对。可手动核对后继续。", j.Closed, j.Missing, j.Held)
		return nil
	}
	if j.BlockAfter {
		for _, author := range j.Authors {
			if author.Receipt == "" || author.Block != "" {
				continue
			}
			if j.Verifying {
				j.Phase = "block"
			} else {
				j.startScan(true)
			}
			return nil
		}
	}
	j.Status, j.Reason = "completed", "清理任务已完成。"
	return nil
}

func (c *creatorAutomation) blockBiliCleanupJobAuthor(ctx context.Context, b *biliWorkbench, a creatorPlatformAccount, j *biliCleanupJob, allowWrite func() error) error {
	if !j.BlockAfter || !j.Verifying || len(j.Pages) != 0 || j.Closed+j.Missing+j.Held != 0 || j.Cursor != len(j.Comments) {
		return errors.New("清理范围尚未全部核实")
	}
	for _, author := range j.Authors {
		if author.Receipt == "" || author.Block != "" {
			continue
		}
		in := biliWorkbenchInput{AccountMID: a.ID, CleanupAuthor: author.UID, RequestID: author.Receipt, beforeWrite: allowWrite}
		out, err := b.blockCleanedAuthor(ctx, c.chat.home.dataDir, a.Fish, a.Owner, in)
		if err != nil {
			return err
		}
		author.Block = biliString(out["state"])
		return nil
	}
	j.Status, j.Reason = "completed", "清理及回拉黑核对已完成。"
	return nil
}

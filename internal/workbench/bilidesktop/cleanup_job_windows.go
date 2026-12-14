package bilidesktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/biliplatform"
)

type cleanupAuthor struct {
	UID   string `json:"uid"`
	Name  string `json:"name"`
	Block string `json:"block"`
}
type cleanupJob struct {
	ID        string          `json:"id"`
	Status    string          `json:"status"`
	Phase     string          `json:"phase"`
	Reason    string          `json:"reason"`
	Read      int             `json:"read_works"`
	Total     int             `json:"total_works"`
	Deleted   int             `json:"deleted"`
	Accepted  int             `json:"accepted"`
	Observed  int             `json:"observed_authors"`
	Authors   []cleanupAuthor `json:"authors"`
	Block     bool            `json:"block_after"`
	UID       string          `json:"uid"`
	Works     []string        `json:"works"`
	Login     string          `json:"login"`
	Finishing bool            `json:"finishing"`
}

func (j cleanupJob) allows(a account, id string) bool {
	return j.Status == "running" && j.Login == a.Revision && j.ID == id
}
func (l *Library) cleanupLock(a account) (func(), error) {
	unlock, e := hostfile.TryLock(filepath.Join(l.dir, "cleanup-"+a.MID+".lock"))
	if e != nil {
		return nil, errCleanupBusy
	}
	return unlock, nil
}
func (l *Library) cleanupCommand(ctx, lifetime context.Context, a account, q cleanupInput) (any, error) {
	unlock, lockErr := l.cleanupLock(a)
	owned := unlock != nil
	defer func() {
		if owned {
			unlock()
		}
	}()
	if q.Action == "job" {
		state, e := l.cleanupState(ctx, a.MID, nil)
		if e != nil {
			return nil, e
		}
		if state.Job.ID == "" {
			return map[string]string{"status": "none"}, nil
		}
		if state.Job.Status == "running" && owned {
			state, e = l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
				if d.Job.Status == "running" {
					d.Job.Status = "paused"
					d.Job.Reason = "执行进程已结束，请核对范围后再继续。"
				}
				return nil
			})
		}
		j := state.Job
		j.Accepted, j.Deleted = 0, 0
		for _, r := range state.Receipts {
			if r.Job == j.ID {
				if r.State == "verified" {
					j.Deleted++
				}
				if r.State == "accepted" {
					j.Accepted++
				}
			}
		}
		j.Finishing = !owned && j.Status != "running"
		j.Login = ""
		return j, e
	}
	if q.Action == "start" || q.Action == "resume" {
		if lockErr != nil {
			return nil, lockErr
		}
	}
	state, e := l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
		j := &d.Job
		if !l.CurrentLogin(a.MID, a.Revision) || !cleanupID.MatchString(q.ID) {
			return errCleanup
		}
		if q.Action != "start" && q.ID != j.ID {
			return errCleanup
		}
		switch q.Action {
		case "start":
			if j.ID != "" && j.Status != "cancelled" && j.Status != "completed" || q.ID == j.ID {
				return errCleanupBusy
			}
			if len(q.Works) == 0 || q.UID != "" && (!positive.MatchString(q.UID) || len(q.UID) > 20 || q.UID == a.MID || q.Block) {
				return errCleanup
			}
			ids := map[string]bool{}
			for _, id := range q.Works {
				if ids[id] || !cleanupWork.MatchString(id) {
					return errCleanup
				}
				ids[id] = true
			}
			for _, r := range d.Receipts {
				if r.Job == q.ID {
					return errCleanup
				}
			}
			*j = cleanupJob{ID: q.ID, UID: q.UID, Works: q.Works, Total: len(q.Works), Block: q.Block}
		case "resume":
			if j.Status != "paused" && j.Status != "review" {
				return errCleanup
			}
		case "pause":
			if j.Status != "running" {
				return errCleanup
			}
			j.Status = "paused"
			j.Reason = "已暂停。继续前会重新读取评论，已提交的请求无法撤回。"
			return nil
		case "cancel":
			if j.Status == "completed" || j.Status == "cancelled" {
				return errCleanup
			}
			j.Status = "cancelled"
			j.Reason = "已停止后续清理。已提交的请求无法撤回。"
			return nil
		default:
			return errCleanup
		}
		j.Login = a.Revision
		j.Status = "running"
		j.Phase = "catalog"
		j.Read = 0
		j.Reason = ""
		return nil
	})
	if e != nil {
		return nil, e
	}
	j := state.Job
	if j.Status == "running" {
		owned = false
		go l.runCleanup(lifetime, a, j, unlock)
	} else {
		j.Finishing = !owned
	}
	j.Login = ""
	return j, nil
}

func (l *Library) checkCatalog(ctx context.Context, a account, j cleanupJob) error {
	nav, e := l.cleanupLogin(ctx, a)
	if e != nil {
		return e
	}
	videos, e := biliplatform.AllVideos(ctx, l.reader(a.Cookie), a.MID, nav)
	if e != nil {
		return e
	}
	available := map[string]bool{}
	for _, w := range videos.Items {
		available[w.ID] = true
	}
	for _, id := range j.Works {
		if !available[id] {
			return errCleanup
		}
	}
	if j.Block && len(available) != len(j.Works) {
		return errors.New("全部公开作品范围已变化，请刷新作品再核对回拉黑范围")
	}
	return nil
}

// A paused or interrupted task always re-scans its original scope. Only
// receipts from that task can authorize the optional post-cleanup block.
func (l *Library) runCleanup(parent context.Context, a account, j cleanupJob, unlock func()) {
	defer unlock()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	id := j.ID
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				d, e := l.cleanupState(ctx, a.MID, nil)
				if e != nil || !d.Job.allows(a, id) || !l.CurrentLogin(a.MID, a.Revision) {
					cancel()
					return
				}
			}
		}
	}()
	progress := func(phase string) error {
		j.Phase = phase
		if !l.CurrentLogin(a.MID, a.Revision) {
			return errChanged
		}
		_, e := l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
			if !d.Job.allows(a, id) {
				return context.Canceled
			}
			d.Job = j
			return nil
		})
		return e
	}
	authors := map[string]int{}
	for i, v := range j.Authors {
		authors[v.UID] = i
	}
	remember := func(r cleanupRow) {
		if _, ok := authors[r.UID]; !ok {
			authors[r.UID] = len(j.Authors)
			j.Authors = append(j.Authors, cleanupAuthor{UID: r.UID, Name: r.Name})
		}
	}
	run := func() error {
		if e := l.checkCatalog(ctx, a, j); e != nil {
			return e
		}
		// First collect candidates. A second full pass verifies the actual
		// outcome. It must never silently expand the approved deletion set.
		for pass := 0; pass < 2; pass++ {
			j.Read = 0
			held := 0
			seen := map[string]bool{}
			relations := map[string]string{}
			var targets []cleanupRow
			for _, work := range j.Works {
				if e := progress("scan"); e != nil {
					return e
				}
				s, e := l.scanCleanup(ctx, a, work)
				if e != nil {
					return e
				}
				j.Read++
				if s.Snap.Closed {
					held++
					continue
				}
				d, e := l.cleanupState(ctx, a.MID, nil)
				if e != nil {
					return e
				}
				var keys []string
				for k, r := range d.Receipts {
					if r.Job != id || r.Work != work {
						continue
					}
					if r.State == "unknown" {
						return errCleanupUnknown
					}
					if r.State == "accepted" || r.State == "verified" {
						keys = append(keys, k)
					}
				}
				if len(keys) > 0 {
					if e = l.verifyRemoved(ctx, a, s, work, keys); e != nil {
						return e
					}
				}
				if e = progress("relations"); e != nil {
					return e
				}
				nav, e := l.cleanupLogin(ctx, a)
				if e != nil {
					return e
				}
				for _, r := range s.rows(work) {
					if !positive.MatchString(r.UID) {
						held++
						continue
					}
					if r.UID == a.MID {
						continue
					}
					seen[r.UID] = true
					if j.UID != "" {
						if r.UID != j.UID {
							continue
						}
					} else {
						if _, ok := relations[r.UID]; !ok {
							if len(relations) > 0 {
								if e = cleanupWait(ctx, 1500*time.Millisecond); e != nil {
									return e
								}
							}
							relation, _, e := l.cleanupRelation(ctx, a, r.UID, nav)
							if e != nil {
								return e
							}
							relations[r.UID] = relation
						}
						if relations[r.UID] == "unknown" {
							held++
							continue
						}
						if relations[r.UID] != "blocked" {
							continue
						}
					}
					remember(r)
					if len(r.Children) > 0 || pass == 1 {
						held++
						continue
					}
					targets = append(targets, r)
				}
				j.Observed = max(j.Observed, len(seen))
			}
			if pass == 1 {
				if held > 0 {
					return fmt.Errorf("仍有 %d 处评论区、作者或楼层待核对，请手动检索。带楼中楼的主评论需要单独确认。", held)
				}
				break
			}
			for _, r := range targets {
				if e := progress("delete"); e != nil {
					return e
				}
				outcome, e := l.cleanupWrite(ctx, a, r, id, j.UID != "", false)
				if e != nil {
					return e
				}
				if outcome == "accepted" {
					j.Accepted++
				}
			}
		}
		if !j.Block {
			return nil
		}
		if e := l.checkCatalog(ctx, a, j); e != nil {
			return e
		}
		d, e := l.cleanupState(ctx, a.MID, nil)
		if e != nil {
			return e
		}
		for i, author := range j.Authors {
			if author.Block != "" {
				continue
			}
			prior := d.Receipts["block/"+author.UID]
			if prior.State == "unknown" {
				return errCleanupUnknown
			}
			if prior.Job == id && prior.State == "blocked" {
				j.Authors[i].Block = "accepted"
				continue
			}
			for _, r := range d.Receipts {
				if r.Job != id || r.State != "verified" || r.UID != author.UID {
					continue
				}
				if e = progress("block"); e != nil {
					return e
				}
				row := cleanupRow{Work: r.Work, Root: r.Root, ID: r.Target, UID: r.UID, Name: r.Name}
				outcome, e := l.cleanupWrite(ctx, a, row, id, false, true)
				if e != nil {
					return e
				}
				j.Authors[i].Block = outcome
				break
			}
		}
		return nil
	}
	err := run()
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	_, _ = l.cleanupState(save, a.MID, func(d *cleanupData) error {
		if d.Job.ID != id {
			return errCleanup
		}
		if d.Job.Status != "running" {
			j.Status = d.Job.Status
			j.Reason = d.Job.Reason
		} else if errors.Is(err, context.Canceled) || parent.Err() != nil {
			j.Status = "paused"
			j.Reason = "账号或执行进程已变化，请核对原范围后再继续。"
		} else if err != nil {
			j.Status = "review"
			j.Reason = err.Error()
		} else {
			j.Status = "completed"
			j.Reason = "已重新读取评论并核对清理结果。"
		}
		j.Accepted, j.Deleted = 0, 0
		for _, r := range d.Receipts {
			if r.Job != id {
				continue
			}
			if r.State == "verified" {
				j.Deleted++
			}
			if r.State == "accepted" {
				j.Accepted++
			}
		}
		d.Job = j
		return nil
	})
}

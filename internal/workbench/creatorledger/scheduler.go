package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/creatorcoord"
)

// Poll keeps the app's original startup grace period. A short write interval
// uses the same timer as the poll loop, so shutdown leaves no queued callbacks.
func Poll(ctx context.Context, wake <-chan struct{}, step func(context.Context) time.Time) {
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	var scheduled time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		if !scheduled.After(time.Now()) {
			scheduled = time.Time{}
		}
		call, cancel := context.WithTimeout(ctx, 4*time.Minute)
		next := step(call)
		cancel()
		if !next.IsZero() && (scheduled.IsZero() || next.Before(scheduled)) {
			scheduled = next
		}
		delay := time.Minute
		if !scheduled.IsZero() {
			delay = min(delay, max(0, time.Until(scheduled)))
		}
		timer.Reset(delay)
	}
}

// Driver keeps account secrets, platform permissions and actual operations in
// the owning app. Only the scheduler touches the round's retry state.
type Driver struct {
	Idle    func(context.Context)
	Scan    func(context.Context) error
	Advance func(context.Context, Settings, Round) Result
}

// Tick owns this ledger and account for the complete read/dispatch/commit
// cycle. The OS releases the lock after a crash. Re-read the queue only after
// acquiring it, so a stale candidate cannot bypass a persisted delay.
func (d Driver) Tick(ctx context.Context, db *sql.DB, directory, scope string) (time.Time, error) {
	var none time.Time
	if scope == "" || directory == "" || d.Advance == nil {
		return none, errors.New("缺少回合执行账号或应用")
	}
	release, err := hostfile.TryLock(filepath.Join(directory, "round-"+roundKey(scope)+".lock"))
	if hostfile.IsLockBusy(err) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	defer release()
	setting, err := ReadSettings(ctx, db, scope)
	if err != nil {
		return none, err
	}
	// The old owner is gone. Keep every target receipt, operation ID and
	// activation time intact. Only queued actions remain eligible.
	if _, err = db.ExecContext(ctx, `UPDATE round SET state='pending',reason='上次执行中断，按原进度继续核对'
 WHERE scope=? AND state='running'`, scope); err != nil {
		return none, err
	}
	now := time.Now()
	if err := Settle(ctx, db, scope, now); err != nil {
		return none, err
	}
	round, err := Due(ctx, db, scope, setting, now)
	if err != nil {
		return none, err
	}
	if round != nil && round.Manual {
		return d.Execute(ctx, db, scope, setting, *round)
	}
	if !setting.Likes && !setting.Replies {
		if round == nil {
			if d.Idle != nil {
				d.Idle(ctx)
			}
			return none, nil
		}
	} else if d.Scan != nil {
		scan, cancel := context.WithTimeout(ctx, 70*time.Second)
		err = d.Scan(scan)
		cancel()
		if err != nil {
			return none, err
		}
		setting, err = ReadSettings(ctx, db, scope)
		if err != nil {
			return none, err
		}
		round, err = Due(ctx, db, scope, setting, time.Now())
		if err != nil || round == nil {
			return none, err
		}
	}
	if round == nil {
		return none, nil
	}
	run, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return d.Execute(run, db, scope, setting, *round)
}

type Result struct {
	Err error
	// The next permitted platform write, distinct from a failed attempt.
	NextWrite time.Time
	// Pause has no deadline. Backoff has a provider-supplied deadline.
	Paused   bool
	Backoff  time.Time
	Progress bool
}

// Execute runs a selected round under Tick's account lock. Losing a race
// with cancellation or a previous completion must never reactivate a round.
func (d Driver) Execute(ctx context.Context, db *sql.DB, scope string, settings Settings, round Round) (time.Time, error) {
	var none time.Time
	started, err := db.ExecContext(ctx, `UPDATE round SET state='running',reason='',next=0
 WHERE id=? AND scope=? AND state='pending' AND attempts=? AND next=?`, round.ID, scope, round.Attempts, round.Next)
	if err != nil {
		return none, err
	}
	if count, e := started.RowsAffected(); e != nil || count != 1 {
		return none, e
	}
	result := d.Advance(ctx, settings, round)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return finish(save, db, scope, round, result, time.Now())
}

func finish(ctx context.Context, db *sql.DB, scope string, r Round, result Result, now time.Time) (time.Time, error) {
	var none time.Time
	if result.Err == nil {
		_, err := db.ExecContext(ctx, `UPDATE round SET state=CASE WHEN EXISTS(SELECT 1 FROM event e WHERE e.round=round.id AND e.scope=round.scope AND
 (like_state='queued' OR reply_state='queued')) OR (manual=0 AND due>?) THEN 'pending' ELSE 'completed' END,
 reason=CASE WHEN EXISTS(SELECT 1 FROM event e WHERE e.round=round.id AND e.scope=round.scope AND (like_state='uncertain' OR reply_state='uncertain')) THEN '平台回执未确认'
 WHEN EXISTS(SELECT 1 FROM event e WHERE e.round=round.id AND e.scope=round.scope AND (like_state='failed' OR reply_state='failed')) THEN '部分互动失败' ELSE '' END,
 next=0,attempts=0 WHERE id=? AND scope=? AND state='running'`, now.Unix(), r.ID, scope)
		return none, err
	}
	reason := result.Err.Error()
	attempts := r.Attempts
	next := now.Add(time.Minute).Unix()
	switch {
	case !result.NextWrite.IsZero():
		next = result.NextWrite.Truncate(time.Second).Add(time.Second).Unix()
		attempts = 0
	case result.Paused:
		next = 0
	case !result.Backoff.IsZero():
		next = result.Backoff.Unix()
		if result.Backoff.Nanosecond() != 0 {
			next++
		}
	case result.Progress && now.Before(time.Unix(r.Due, 0).Add(Window)):
		// Waiting on an existing task does not itself consume a retry.
	default:
		before, after := 0, 0
		for _, e := range r.Comments {
			if e.Like == "queued" {
				before++
			}
			if e.Reply == "queued" {
				before++
			}
		}
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM((like_state='queued')+(reply_state='queued')),0)
 FROM event WHERE round=? AND scope=?`, r.ID, scope).Scan(&after); err != nil {
			return none, err
		}
		if after < before {
			attempts = 0
		} else {
			attempts++
			next = now.Add(time.Duration(attempts) * time.Minute).Unix()
		}
	}
	updated, err := db.ExecContext(ctx, `UPDATE round SET state='pending',reason=?,next=?,attempts=?
 WHERE id=? AND scope=? AND state='running'`, reason, next, attempts, r.ID, scope)
	if err != nil {
		return none, err
	}
	if n, e := updated.RowsAffected(); n != 1 || e != nil {
		return none, e
	}
	if attempts >= MaxAttempts {
		return none, Settle(ctx, db, scope, now)
	}
	if next == 0 {
		return none, nil
	}
	return time.Unix(next, 0), nil
}

// RunAccount acquires the shared platform identity before opening any private queue.
// Keep ownership through receipt persistence and DB shutdown.
func RunAccount(ctx context.Context, app, account, directory, scope string, configure func(*sql.DB) Driver) (time.Time, error) {
	release, err := creatorcoord.Local(app, account)
	if err != nil {
		return time.Time{}, err
	}
	defer release()
	db, err := Open(ctx, directory)
	if err != nil {
		return time.Time{}, err
	}
	defer db.Close()
	return configure(db).Tick(ctx, db, directory, scope)
}

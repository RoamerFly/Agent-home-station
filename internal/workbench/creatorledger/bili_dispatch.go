package creatorledger

import (
	"context"
	"database/sql"
	"math/rand/v2"
	"strings"
	"sync"
	"time"
)

type BiliDispatch struct {
	Allow          func(int64) error
	Pause, Danmaku func() error
	Lock           sync.Locker
	Next           *time.Time
	Withdrawn      error
	Execute        func(action, text string, before func() error) (BiliReceipt, error)
}

func (d BiliDispatch) Run(ctx context.Context, db *sql.DB, scope, round string, event Comment, field string) error {
	queued := func() (bool, error) { return ActionQueued(ctx, db, scope, round, event, field) }
	if ok, err := queued(); err != nil || !ok {
		return err
	}
	if event.Danmaku {
		return d.Danmaku()
	}
	after, text := event.ReplyAfter, event.Draft
	if field == "like_state" {
		after, text = event.LikeAfter, ""
	}
	if err := d.Allow(after); err != nil {
		return err
	}
	if err := d.Pause(); err != nil {
		return err
	}
	if delay := time.Until(*d.Next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	before := func() error {
		if err := d.Pause(); err != nil {
			return err
		}
		if err := d.Allow(after); err != nil {
			return err
		}
		ok, err := queued()
		if err != nil {
			return err
		}
		if !ok {
			return d.Withdrawn
		}
		*d.Next = time.Now().Add(time.Duration(6+rand.IntN(10)) * time.Second)
		return nil
	}
	d.Lock.Lock()
	defer d.Lock.Unlock()
	if ok, err := queued(); err != nil || !ok {
		return err
	}
	r, err := d.Execute(strings.TrimSuffix(field, "_state"), text, before)
	if err != nil {
		return err
	}
	if r.State == "not_submitted" && r.Failure == d.Withdrawn.Error() {
		return nil
	}
	if err := SettleBili(ctx, db, scope, round, event, field, r); err != nil {
		return err
	}
	return d.Pause()
}

package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// BiliScanPosition describes the next catalog read, not evidence that every
// preceding work was accessible. Page and position are both one-based.
type BiliScanPosition struct {
	Page       int    `json:"page"`
	Position   int    `json:"position"`
	NextWork   string `json:"-"`
	Updated    int64  `json:"updated"`
	Incomplete bool   `json:"incomplete"`
}

func ReadBiliScan(ctx context.Context, db SettingsReader, scope string, revision int64) (BiliScanPosition, error) {
	var pos BiliScanPosition
	err := db.QueryRowContext(ctx, `SELECT page,position,next_work,updated,incomplete FROM bili_comment_scan WHERE scope=? AND revision=?`, scope, revision).Scan(&pos.Page, &pos.Position, &pos.NextWork, &pos.Updated, &pos.Incomplete)
	if errors.Is(err, sql.ErrNoRows) {
		return BiliScanPosition{Page: 1, Position: 1}, nil
	}
	if err == nil && (pos.Page < 1 || pos.Position < 1 || pos.Position > biliPageSize) {
		return BiliScanPosition{}, ErrCursor
	}
	return pos, err
}

func saveBiliScan(ctx context.Context, db *sql.DB, scope string, revision int64, pos BiliScanPosition) error {
	result, err := db.ExecContext(ctx, `INSERT INTO bili_comment_scan(scope,revision,page,position,next_work,updated,incomplete)
 SELECT scope,revision,?,?,?,?,? FROM settings WHERE scope=? AND revision=? AND (likes OR replies)
 ON CONFLICT(scope) DO UPDATE SET revision=excluded.revision,page=excluded.page,position=excluded.position,
 next_work=excluded.next_work,updated=excluded.updated,incomplete=excluded.incomplete`, pos.Page, pos.Position, pos.NextWork, time.Now().UnixMilli(), pos.Incomplete, scope, revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("互动设置已变更，已停止本轮作品扫描")
	}
	return err
}

func CloseBiliComments(ctx context.Context, db *sql.DB, scope, work string) error {
	_, err := db.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'comments_closed' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' THEN 'comments_closed' ELSE reply_state END
WHERE scope=? AND work=? AND id NOT LIKE 'dm:%' AND (like_state='queued' OR reply_state='queued')`, scope, work)
	return err
}

const biliPageSize = 6

// BiliScanner owns automatic rotation only. Manual full scans always start
// at the top and neither read nor replace the background cursor.
type BiliScanner struct {
	Page   func(page, size int) ([]string, bool, error)
	Visit  func(work string) error
	Paused func() bool
}

func (s BiliScanner) Scan(ctx context.Context, db *sql.DB, scope string, manual bool) error {
	if manual {
		for page := 1; ; page++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			ids, more, err := s.Page(page, biliPageSize)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := s.Visit(id); err != nil {
					return err
				}
			}
			if !more {
				return nil
			}
		}
	}
	settings, err := ReadSettings(ctx, db, scope)
	if err != nil || !settings.Likes && !settings.Replies {
		return err
	}
	pos, err := ReadBiliScan(ctx, db, scope, settings.Revision)
	if err != nil {
		return err
	}
	incomplete := pos.Incomplete && (pos.Page != 1 || pos.Position != 1)
	visit := func(id string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := s.Visit(id)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if s.Paused() {
				return err
			}
			// One unavailable video must not starve older works. It is retried
			// in the next rotation, without claiming complete coverage.
			incomplete = true
		}
		return nil
	}
	first, more, err := s.Page(1, biliPageSize)
	if err != nil {
		return err
	}
	ids := first
	newest := ""
	if (pos.Page > 1 || pos.Position > 1) && len(first) > 0 {
		newest = first[0]
		if err := visit(newest); err != nil {
			return err
		}
	}
	if pos.Page > 1 {
		if !more {
			return saveBiliScan(ctx, db, scope, settings.Revision, BiliScanPosition{Page: 1, Position: 1, Incomplete: incomplete})
		}
		ids, more, err = s.Page(pos.Page, biliPageSize)
		if err != nil {
			return err
		}
	}
	offset := pos.Position - 1
	if pos.NextWork != "" {
		if i := slices.Index(ids, pos.NextWork); i >= 0 {
			offset = i
		}
	}
	save := func(page, position int, next string) error {
		return saveBiliScan(ctx, db, scope, settings.Revision, BiliScanPosition{Page: page, Position: position, NextWork: next, Incomplete: incomplete})
	}
	visited := 0
	for i := offset; i < len(ids); i++ {
		if ids[i] != newest {
			if err := visit(ids[i]); err != nil {
				return err
			}
			visited++
		}
		if i+1 < len(ids) {
			if err := save(pos.Page, i+2, ids[i+1]); err != nil {
				return err
			}
			if visited >= 2 {
				return nil
			}
		}
	}
	if more {
		return save(pos.Page+1, 1, "")
	}
	return save(1, 1, "")
}

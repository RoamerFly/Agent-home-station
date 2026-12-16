// Package browsecache stores complete, account-scoped browsing snapshots.
package browsecache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const Schema = `CREATE TABLE IF NOT EXISTS creator_browse(
 scope TEXT NOT NULL, kind TEXT NOT NULL, work TEXT NOT NULL, page TEXT NOT NULL, payload BLOB NOT NULL, checked INTEGER NOT NULL,
 PRIMARY KEY(scope,kind,work,page)
);
`

func Read(ctx context.Context, db *sql.DB, scope, kind, work, page string, into any) (int64, error) {
	var checked int64
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT payload,checked FROM creator_browse WHERE scope=? AND kind=? AND work=? AND page=?",
		scope, kind, work, page).Scan(&raw, &checked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return checked, json.Unmarshal(raw, into)
}

func Write(ctx context.Context, db *sql.DB, scope, kind, work, page string, value any, observed int64) error {
	_, err := write(ctx, db, scope, kind, work, page, value, observed)
	return err
}

// WriteTx reports whether this observation is still current so callers can
// reject associated work when a newer snapshot won the race.
func WriteTx(ctx context.Context, tx *sql.Tx, scope, kind, work, page string, value any, observed int64) (bool, error) {
	return write(ctx, tx, scope, kind, work, page, value, observed)
}

type writer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func write(ctx context.Context, db writer, scope, kind, work, page string, value any, observed int64) (bool, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	result, err := db.ExecContext(ctx, `INSERT INTO creator_browse(scope,kind,work,page,payload,checked) VALUES(?,?,?,?,?,?)
 ON CONFLICT(scope,kind,work,page) DO UPDATE SET payload=excluded.payload,checked=excluded.checked
 WHERE excluded.checked>=creator_browse.checked`, scope, kind, work, page, raw, observed)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

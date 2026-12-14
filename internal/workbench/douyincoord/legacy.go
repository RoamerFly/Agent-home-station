package douyincoord

import (
	"context"
	"database/sql"
	"wechat-bot/internal/workbench/creatorledger"
)

// ReadLikes includes only records scoped to this owner and creator.
func (a *Archive) ReadLikes(ctx context.Context, file, owner, account string) error {
	return creatorledger.Snapshot(ctx, file, func(db *sql.Tx) error {
		// The grant and profile may have rotated. The database belongs to one
		// workspace and stores the owner and creator UID digest on every row.
		rows, e := db.QueryContext(ctx, `SELECT work_id,comment_id,state,submitted,code FROM comment_likes WHERE owner=? AND account=? AND (state='applied' OR submitted<>0)`, owner, account)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var work, id, state, code string
			var submitted int
			if e := rows.Scan(&work, &id, &state, &submitted, &code); e != nil {
				return e
			}
			switch {
			case state == "applied" && (code == "already_applied" || code == "applied" && submitted == 1):
				a.Add(work, id, State{Like: "liked"})
			case submitted == 1 && state == "unknown" && code != "platform_rejected":
				a.Add(work, id, State{Like: "uncertain"})
			default:
				a.Unverified++
			}
		}
		return rows.Err()
	})
}

// CheckEvents only counts unmatched notifications. A notification ID alone
// is never sufficient evidence of a reply to a particular comment.
func (a *Archive) CheckEvents(ctx context.Context, file, scope string, verified func(string, string, string, string) bool) error {
	return creatorledger.Snapshot(ctx, file, func(db *sql.Tx) error {
		rows, e := db.QueryContext(ctx, `SELECT operation,id,work,root FROM event WHERE scope=? AND reply_state IN ('accepted','uncertain')`, scope)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var operation, id, work, target string
			if e := rows.Scan(&operation, &id, &work, &target); e != nil {
				return e
			}
			if !verified(operation, id, work, target) {
				a.Orphans++
			}
		}
		return rows.Err()
	})
}

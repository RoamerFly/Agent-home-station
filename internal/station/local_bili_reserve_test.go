package station

import (
	"context"
	"database/sql"
	"time"
	"wechat-bot/internal/workbench/creatorledger"
)

func reserveBiliReview(ctx context.Context, db *sql.DB, scope, workID string, events []creatorComment, targets map[string]creatorReplyTarget) error {
	return creatorledger.CommitBiliScan(ctx, db, scope, workID, creatorledger.BiliObservation{Snapshot: biliBrowseComments{}, Observed: time.Now().UnixMilli(), Events: events, Review: targets})
}

package station

import (
	"context"
	"database/sql"
	"path/filepath"

	"wechat-bot/internal/workbench/creatorledger"
)

type creatorComment = creatorledger.Comment
type creatorRound = creatorledger.Round
type creatorMention = creatorledger.Mention
type creatorAutomationSettings = creatorledger.Settings

func openCreatorLedger(ctx context.Context, dataDir string) (*sql.DB, error) {
	dir := filepath.Join(stationApplicationsDir(dataDir), "creator-workbench")
	return creatorledger.Open(ctx, dir)
}

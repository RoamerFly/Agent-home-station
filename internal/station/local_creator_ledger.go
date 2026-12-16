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

func creatorLedgerDir(dataDir string) string {
	return filepath.Join(stationApplicationsDir(dataDir), "creator-workbench")
}

func openCreatorLedger(ctx context.Context, dataDir string) (*sql.DB, error) {
	return creatorledger.Open(ctx, creatorLedgerDir(dataDir))
}

package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"time"
)

const (
	biliCleanupRelationPath = "/x/space/wbi/acc/relation"
	biliCleanupBlockPath    = "/x/relation/modify"
)

// An outgoing block is in relation. Only the reverse record, addressed to
// the signed-in viewer, can establish a block by the comment author.
func biliCleanupRelation(data map[string]any, viewer, author string) string {
	outgoing := biliMap(data["relation"])
	reverse := biliMap(data["be_relation"])
	matches := func(record map[string]any, expected string) bool {
		mid := biliString(record["mid"])
		// Bilibili represents a neutral relationship as mid=0, attribute=0.
		return mid == expected || (mid == "" || mid == "0") && biliString(record["attribute"]) == "0"
	}
	if !matches(outgoing, author) || !matches(reverse, viewer) {
		return "unknown"
	}
	switch biliString(reverse["attribute"]) {
	case "128":
		return "blocked"
	case "0", "1", "2", "6":
		return "unmarked"
	default:
		return "unknown"
	}
}

func (b *biliWorkbench) readCleanupRelation(ctx context.Context, cookie, viewer, author string, nav map[string]any) (string, error) {
	data, err := b.cleanupRelationship(ctx, cookie, author, nav)
	if err != nil {
		var response *biliResponseError
		if errors.As(err, &response) && response.code == -404 {
			return "unknown", nil
		}
		return "", err
	}
	return biliCleanupRelation(data, viewer, author), nil
}

func (b *biliWorkbench) cleanupRelationship(ctx context.Context, cookie, author string, nav map[string]any) (map[string]any, error) {
	q := url.Values{"mid": {author}}
	if err := biliSignSpace(q, nav, time.Now().Unix()); err != nil {
		return nil, err
	}
	return b.api(ctx, biliCleanupRelationPath, q, cookie, false)
}

func (b *biliWorkbench) blockCleanedAuthor(ctx context.Context, dataDir, fish, owner string, in biliWorkbenchInput) (map[string]any, error) {
	if !biliRequestID.MatchString(in.RequestID) || !biliInteger.MatchString(in.AccountMID) {
		return nil, errors.New("需要当前 B 站账号及成功删除的清理回执")
	}
	cookie := b.cookie()
	csrf := biliCookieValue(cookie, "bili_jct")
	if csrf == "" {
		return nil, errors.New("请先连接 B 站账号")
	}
	nav, err := b.api(ctx, "/x/web-interface/nav", nil, cookie, false)
	if err != nil {
		return nil, err
	}
	if nav["isLogin"] != true || biliString(nav["mid"]) != in.AccountMID {
		return nil, errors.New("B 站账号已变化")
	}
	var receipt struct {
		State   string            `json:"state"`
		Action  string            `json:"action"`
		Account string            `json:"account_mid"`
		Record  biliCleanupRecord `json:"cleanup_record"`
		Result  struct {
			AlreadyDeleted bool `json:"already_deleted"`
		} `json:"result"`
	}
	raw, err := os.ReadFile(b.operationReceiptPath(in.RequestID))
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.State != "accepted" || receipt.Action != "delete" ||
		receipt.Account != in.AccountMID || receipt.Record.DeletedAt == 0 || receipt.Result.AlreadyDeleted {
		return nil, errors.New("找不到此账号已成功删除的清理回执")
	}
	author := receipt.Record.UID
	if !biliInteger.MatchString(author) || author == in.AccountMID || in.CleanupAuthor != author {
		return nil, errors.New("清理回执的评论作者不匹配")
	}
	db, err := openCreatorLedger(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	scope := localCheckpointKey("creator-automation-v1", fish, owner, "bilibili", in.AccountMID)
	var logged bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bili_cleanup_log WHERE scope=? AND uid=? AND sent_at=? AND deleted_at=?)`,
		scope, author, receipt.Record.SentAt, receipt.Record.DeletedAt).Scan(&logged)
	if err != nil {
		return nil, err
	}
	if !logged {
		return nil, errors.New("删除回执尚未同步到当前账号的清理记录")
	}

	data, err := b.cleanupRelationship(ctx, cookie, author, nav)
	if err != nil {
		return nil, err
	}
	outgoing := biliMap(data["relation"])
	if biliString(outgoing["mid"]) == author && biliString(outgoing["attribute"]) == "128" {
		return map[string]any{"state": "already_blocked"}, nil
	}
	if biliCleanupRelation(data, in.AccountMID, author) != "blocked" {
		return map[string]any{"state": "skipped", "reason": "B 站未确认对方仍拉黑当前账号"}, nil
	}
	form := url.Values{"fid": {author}, "act": {"5"}, "re_src": {"11"}, "csrf": {csrf}}
	if _, err := b.api(ctx, biliCleanupBlockPath, form, cookie, true); err != nil {
		return nil, err
	}
	return map[string]any{"state": "accepted"}, nil
}

func (b *biliWorkbench) checkCleanupAuthors(ctx context.Context, cookie, viewer string, nav map[string]any, authors []string) (map[string]any, error) {
	if len(authors) == 0 || len(authors) > biliCommentPageSize {
		return nil, errors.New("每批需要 1 至 20 个评论作者 UID")
	}
	for _, id := range authors {
		if !biliInteger.MatchString(id) || len(id) > 20 || id == viewer {
			return nil, errors.New("评论作者 UID 无效")
		}
	}
	results := make(map[string]string, len(authors))
	out := map[string]any{"relations": results}
	for _, id := range authors {
		if _, found := results[id]; found {
			continue
		}
		if len(results) > 0 {
			timer := time.NewTimer(1500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		relation, err := b.readCleanupRelation(ctx, cookie, viewer, id, nav)
		if err != nil {
			out["warning"] = err.Error()
			break
		}
		results[id] = relation
	}
	return out, nil
}

type biliCleanupRecord struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	SentAt    int64  `json:"sent_at"`
	DeletedAt int64  `json:"deleted_at"`
}

var (
	errBiliCleanupChanged = errors.New("评论作者或对方拉黑关系已变化，已跳过")
	errBiliCleanupThread  = errors.New("主评论带有楼中楼，需单独勾选确认")
)

func setBiliCleanupEnabled(ctx context.Context, db *sql.DB, scope string, enabled bool, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO bili_cleanup_config(scope,enabled,since) VALUES(?,?,?)
 ON CONFLICT(scope) DO UPDATE SET enabled=excluded.enabled,
 since=CASE WHEN bili_cleanup_config.enabled=0 AND excluded.enabled THEN excluded.since ELSE bili_cleanup_config.since END`, scope, enabled, now.Unix())
	if err != nil {
		return err
	}
	if !enabled {
		if _, err := tx.ExecContext(ctx, "UPDATE bili_cleanup_target SET state='off' WHERE scope=? AND state='queued'", scope); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func biliCleanupHistory(ctx context.Context, db *sql.DB, scope string, offset int) ([]biliCleanupRecord, error) {
	rows, err := db.QueryContext(ctx, `SELECT uid,name,sent_at,deleted_at FROM bili_cleanup_log
 WHERE scope=? ORDER BY deleted_at DESC,rowid DESC LIMIT 51 OFFSET ?`, scope, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []biliCleanupRecord{}
	for rows.Next() {
		var item biliCleanupRecord
		if err := rows.Scan(&item.UID, &item.Name, &item.SentAt, &item.DeletedAt); err != nil {
			return nil, err
		}
		records = append(records, item)
	}
	return records, rows.Err()
}

func queueBiliCleanupComment(ctx context.Context, tx *sql.Tx, scope string, event creatorComment, settings creatorAutomationSettings) error {
	if !settings.Cleanup || event.Time < settings.CleanupSince || !biliInteger.MatchString(event.AuthorUID) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO bili_cleanup_target(scope,work,id,uid,state)
 SELECT e.scope,e.work,e.id,?,'queued' FROM event e JOIN round r ON r.id=e.round
 WHERE e.scope=? AND e.work=? AND e.id=? AND r.state IN ('pending','running')
 ON CONFLICT(scope,work,id) DO NOTHING`, event.AuthorUID, scope, event.Work, event.ID)
	return err
}

// The existing deletion claim deduplicates the four-field history row if
// the browser or scheduler retries after an accepted platform receipt.
func recordBiliCleanup(ctx context.Context, db *sql.DB, scope string, in biliWorkbenchInput, receipt map[string]any) error {
	if receipt["state"] != "accepted" {
		return nil
	}
	var record biliCleanupRecord
	raw, err := json.Marshal(receipt["cleanup_record"])
	if err != nil || json.Unmarshal(raw, &record) != nil || record.UID != in.CleanupAuthor || record.DeletedAt == 0 {
		return errors.New("B 站已受理删除，清理回执暂不可核对")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	claim, err := tx.ExecContext(ctx, `INSERT INTO bili_human_action(scope,work,id,root,kind,state,reply_text)
 VALUES(?,?,?,?,'delete','accepted','') ON CONFLICT DO NOTHING`, scope, in.BVID, in.Target, in.Root)
	if err != nil {
		return err
	}
	if count, err := claim.RowsAffected(); err != nil {
		return err
	} else if count == 1 && biliMap(receipt["result"])["already_deleted"] != true {
		if _, err := tx.ExecContext(ctx, "INSERT INTO bili_cleanup_log(scope,uid,name,sent_at,deleted_at) VALUES(?,?,?,?,?)",
			scope, record.UID, record.Name, record.SentAt, record.DeletedAt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE event SET
 like_state=CASE WHEN like_state='queued' THEN 'skipped' ELSE like_state END,
 reply_state=CASE WHEN reply_state='accepted' THEN 'accepted' ELSE 'deleted' END,
 draft=CASE WHEN reply_state='accepted' THEN draft ELSE '' END
 WHERE scope=? AND work=? AND root=? AND (id=? OR ?=?)`, scope, in.BVID, in.Root, in.Target, in.Target, in.Root); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bili_cleanup_target SET state='deleted' WHERE scope=? AND work=? AND
 (id=? OR (?=? AND id IN (SELECT id FROM event WHERE scope=? AND work=? AND root=?)))`,
		scope, in.BVID, in.Target, in.Target, in.Root, scope, in.BVID, in.Root); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *creatorAutomation) performBiliCleanup(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, event creatorComment, known map[string]string) (bool, error) {
	b := c.chat.home.biliWorkbench
	requestID := localCheckpointKey("creator-cleanup-v1", a.Scope, event.Work, event.ID)
	relation, found := known[event.AuthorUID]
	if _, err := os.Stat(b.operationReceiptPath(requestID)); err == nil {
		// Reconcile a persisted submission even if the relationship subsequently changed.
		relation, found = "blocked", true
	}
	if !found {
		if pause, active := b.platformBackoff(time.Now()); active {
			return false, pause
		}
		var err error
		relation, err = b.readCleanupRelation(ctx, a.Cookie, a.ID, event.AuthorUID, a.Nav)
		if err != nil {
			return false, err
		}
		known[event.AuthorUID] = relation
	}
	state := relation
	if relation == "blocked" {
		lane := c.lane(a.App)
		if delay := time.Until(lane.nextWrite); delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-timer.C:
			}
		}
		in := biliWorkbenchInput{Action: "delete", Kind: "video", BVID: event.Work, Root: event.Root, Target: event.ID,
			CleanupAuthor: event.AuthorUID, AccountMID: a.ID,
			RequestID: requestID,
			beforeWrite: func() error {
				var enabled bool
				err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bili_cleanup_config s
 JOIN bili_cleanup_target t ON t.scope=s.scope JOIN event e ON e.scope=t.scope AND e.work=t.work AND e.id=t.id
 JOIN round r ON r.id=e.round WHERE s.scope=? AND s.enabled AND t.work=? AND t.id=? AND t.state='queued'
 AND r.id=? AND r.state='running' AND e.operation='')`, a.Scope, event.Work, event.ID, round.ID).Scan(&enabled)
				if err != nil {
					return err
				}
				owner, ownerErr := c.chat.home.applicationOwner()
				if !enabled || c.chat.stopping.Load() || ownerErr != nil || owner.ID != a.Owner || owner.FishID != a.Fish {
					return errCreatorRoundActionWithdrawn
				}
				lane.nextWrite = time.Now().Add(6 * time.Second)
				return nil
			},
		}
		b.mu.Lock()
		out, err := b.execute(ctx, in)
		b.mu.Unlock()
		if err != nil {
			return false, err
		}
		receipt := biliMap(out)
		switch {
		case receipt["state"] == "accepted":
			save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
			defer cancel()
			return true, recordBiliCleanup(save, db, a.Scope, in, receipt)
		case receipt["cleanup_skipped"] == true:
			state = "skipped"
		case receipt["target_unavailable"] == true:
			state = "unavailable"
		case receipt["comments_closed"] == true:
			state = "skipped"
		case receipt["error"] == errCreatorRoundActionWithdrawn.Error():
			return false, nil
		case receipt["state"] == "not_submitted":
			return false, errors.New(biliString(receipt["error"]))
		default:
			state = "uncertain"
		}
	}
	_, err := db.ExecContext(ctx, "UPDATE bili_cleanup_target SET state=? WHERE scope=? AND work=? AND id=? AND state='queued'",
		state, a.Scope, event.Work, event.ID)
	return false, err
}

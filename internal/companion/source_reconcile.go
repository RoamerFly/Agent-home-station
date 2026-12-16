package companion

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// CanImportUnboundNative permits a management-side re-read only where the
// existing unbound legacy record agrees with the native sender and timestamp.
// A named namespace, quarantine, forgetting or a different identity refuses it.
func (s *Store) CanImportUnboundNative(ctx context.Context, in Input) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Source == nil || in.Source.InstanceID != s.SourceInstanceID() || in.Source.ServerID == "" || in.Sender == "" {
		return false, nil
	}
	at, err := time.Parse(time.RFC3339Nano, in.MessageTime)
	if err != nil {
		return false, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT e.sender,e.at,e.payload,e.suppressed,(SELECT COUNT(*) FROM memory_blocks b WHERE b.scope=e.scope AND b.event_id=e.id)+(SELECT COUNT(*) FROM source_conflicts c WHERE c.event_id=e.id) FROM events e WHERE e.scope=? AND e.trace=? AND e.role='user'", ScopeID(in.Channel, in.Account, in.Thread), in.TraceID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var sender, stamp string
		var raw []byte
		var suppressed, blocked int
		if err = rows.Scan(&sender, &stamp, &raw, &suppressed, &blocked); err != nil {
			return false, err
		}
		var turn Turn
		storedAt, parseErr := time.Parse(time.RFC3339Nano, stamp)
		if json.Unmarshal(raw, &turn) != nil || parseErr != nil || !storedAt.Equal(at) || sender != in.Sender || suppressed != 0 || blocked != 0 || turn.Source != nil && (turn.Source.InstanceID != "" || turn.Source.Integrity == "conflicted" || turn.Source.ServerID != "" && turn.Source.ServerID != in.Source.ServerID) {
			return false, nil
		}
		found = true
	}
	return found, rows.Err()
}

// ReconcileLegacySource is for trusted adapters which have just resolved an
// actual native message. It repairs a historical automatic collision with an
// unknown legacy dataset or one older local-row reuse proven distinct by native
// sender, time and platform identity. It never clears forgetting, manual
// quarantine, or a same-time collision within the current dataset.
func (s *Store) ReconcileLegacySource(ctx context.Context, in Input) (*SourceRef, bool, error) {
	return s.reconcileLegacySource(ctx, in, nil)
}

// ReconcileReviewedSource never creates an event or selects another message
// sharing the native row ID. Restrict restoration to the reviewed revision.
func (s *Store) ReconcileReviewedSource(ctx context.Context, in Input, item SourceAudit) (*SourceRef, bool, error) {
	if item.Scope != ScopeID(in.Channel, in.Account, in.Thread) || item.Trace != in.TraceID || item.Reason != "source_identity_conflict" || item.EventID == "" || item.Revision < 1 || item.Hash == "" {
		return nil, false, nil
	}
	return s.reconcileLegacySource(ctx, in, &item)
}
func (s *Store) reconcileLegacySource(ctx context.Context, in Input, review *SourceAudit) (*SourceRef, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Source == nil || in.Source.InstanceID != s.SourceInstanceID() || in.Source.ServerID == "" || in.Sender == "" || in.TraceID == "" {
		return nil, false, nil
	}
	at, err := time.Parse(time.RFC3339Nano, in.MessageTime)
	if err != nil {
		return nil, false, nil
	}
	id := ScopeID(in.Channel, in.Account, in.Thread)
	sc := copyScope(s.data.Scopes[id])
	position, legacy := -1, false
	historicalBound := ""
	var historicalTurn *Turn
	for i, turn := range sc.Messages {
		if turn.Role != "user" || turn.TraceID != in.TraceID {
			continue
		}
		ref := turn.Source
		if ref == nil || ref.InstanceID == "" {
			if turn.Sender != in.Sender || !turn.Time.Equal(at) || ref != nil && ref.ServerID != in.Source.ServerID {
				legacy = true
			}
			continue
		}
		if ref.InstanceID != in.Source.InstanceID {
			continue
		}
		if turn.Sender != in.Sender && turn.Time.Before(at) && ref.ServerID != in.Source.ServerID &&
			ref.MessageID == in.TraceID && ref.Account == in.Account && ref.Thread == in.Thread &&
			ref.OccurredAt == memoryTime(turn.Time) && ref.Integrity == "conflicted" {
			if historicalBound != "" {
				return nil, false, nil
			}
			historicalBound = turn.EventID
			historicalTurn = &sc.Messages[i]
			continue
		}
		if turn.Sender != in.Sender || !turn.Time.Equal(at) || ref.ServerID != in.Source.ServerID || ref.Account != in.Account || ref.Thread != in.Thread || ref.MessageID != in.TraceID || position >= 0 {
			return nil, false, nil
		}
		position = i
	}
	if position < 0 || legacy && historicalBound != "" || !legacy && historicalBound == "" {
		return nil, false, nil
	}
	turn := sc.Messages[position]
	if review != nil && (turn.EventID != review.EventID || turn.Source.Revision != review.Revision || turn.Source.BodyHash != review.Hash) {
		return nil, false, nil
	}
	if turn.Source.Integrity != "conflicted" {
		return nil, false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var raw []byte
	var revision, suppressed, blocked int
	var hash, text string
	if err = tx.QueryRowContext(ctx, "SELECT revision,suppressed,hash,text,payload FROM events WHERE id=? AND scope=?", turn.EventID, id).Scan(&revision, &suppressed, &hash, &text, &raw); err != nil {
		return nil, false, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM memory_blocks WHERE scope=? AND event_id=?", id, turn.EventID).Scan(&blocked); err != nil {
		return nil, false, err
	}
	if suppressed != 0 || blocked != 0 || turn.Source.Revision != revision || turn.Source.BodyHash != hash {
		return nil, false, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT reason FROM source_conflicts WHERE scope=? AND event_id=?", id, turn.EventID)
	if err != nil {
		return nil, false, err
	}
	count, automatic := 0, true
	for rows.Next() {
		var reason string
		if err = rows.Scan(&reason); err != nil {
			rows.Close()
			return nil, false, err
		}
		count++
		automatic = automatic && reason == "source_identity_conflict"
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, false, err
	}
	if count == 0 || !automatic {
		return nil, false, nil
	}
	if historicalBound != "" {
		var total, automaticCount int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(CASE WHEN reason='source_identity_conflict' THEN 1 ELSE 0 END),0) FROM source_conflicts WHERE scope=? AND event_id=?", id, historicalBound).Scan(&total, &automaticCount); err != nil {
			return nil, false, err
		}
		if total != 1 || automaticCount != 1 {
			return nil, false, nil
		}
		var olderSender, olderAt, olderHash string
		var olderRevision int
		var olderRaw []byte
		if err = tx.QueryRowContext(ctx, "SELECT sender,at,hash,revision,payload FROM events WHERE id=? AND scope=?", historicalBound, id).Scan(&olderSender, &olderAt, &olderHash, &olderRevision, &olderRaw); err != nil {
			return nil, false, err
		}
		var olderPersisted Turn
		if json.Unmarshal(olderRaw, &olderPersisted) != nil || historicalTurn == nil ||
			olderSender != historicalTurn.Sender || olderAt != memoryTime(historicalTurn.Time) ||
			olderRevision != historicalTurn.Source.Revision || olderHash != historicalTurn.Source.BodyHash ||
			olderPersisted.Source == nil || !sameSourceMessage(olderPersisted.Source, historicalTurn.Source) {
			return nil, false, errors.New("source_reconciliation_snapshot_changed")
		}
	}
	var persisted Turn
	if json.Unmarshal(raw, &persisted) != nil || persisted.Source == nil || !sameSourceMessage(persisted.Source, turn.Source) || persisted.Source.BodyHash != hash || persisted.Source.ServerID != in.Source.ServerID || persisted.Sender != in.Sender || !persisted.Time.Equal(at) {
		return nil, false, errors.New("source_reconciliation_snapshot_changed")
	}
	turn.Source = cloneSource(turn.Source)
	turn.Source.Integrity = "verified_import"
	turn.Source.Revision = revision + 1
	for i := range turn.IncomingMedia {
		if turn.IncomingMedia[i].Source.MessageID == "" || turn.IncomingMedia[i].Source.MessageID == in.TraceID {
			turn.IncomingMedia[i].Source = *turn.Source
		}
	}
	encoded, _ := json.Marshal(turn)
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO event_revisions(event_id,revision,text,hash) VALUES(?,?,?,?)", turn.EventID, revision, text, hash); err != nil {
		return nil, false, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO event_revisions(event_id,revision,text,hash) VALUES(?,?,?,?)", turn.EventID, revision+1, text, hash); err != nil {
		return nil, false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE events SET revision=?,payload=? WHERE id=? AND revision=?", revision+1, encoded, turn.EventID, revision); err != nil {
		return nil, false, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM source_conflicts WHERE scope=? AND event_id=? AND reason='source_identity_conflict'", id, turn.EventID); err != nil {
		return nil, false, err
	}
	// Old derived interpretations do not regain authority by restoring raw
	// provenance. They require fresh extraction against the new revision.
	if _, err = tx.ExecContext(ctx, "UPDATE memories SET status='conflicted',version=version+1 WHERE status='active' AND id IN(SELECT memory_id FROM memory_sources WHERE event_id=?)", turn.EventID); err != nil {
		return nil, false, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM embeddings WHERE memory_id IN(SELECT memory_id FROM memory_sources WHERE event_id=?)", turn.EventID); err != nil {
		return nil, false, err
	}
	sc.Messages[position] = turn
	sc.Summary = ""
	sc.SummaryUpdated = time.Time{}
	sc.CompressedCount = 0
	sc.SummaryBoundary = 0
	encoded, _ = json.Marshal(sc)
	if _, err = tx.ExecContext(ctx, "UPDATE scopes SET payload=? WHERE id=?", encoded, id); err != nil {
		return nil, false, err
	}
	if err = bumpMemoryEpoch(tx); err != nil {
		return nil, false, err
	}
	if err = bumpRecallEpoch(tx); err != nil {
		return nil, false, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	s.data.Scopes[id] = sc
	return cloneSource(turn.Source), true, nil
}

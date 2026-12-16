package companion

import (
	"context"
	"encoding/json"
	"errors"
)

func sourceAuditReason(t Turn, at, sender string) string {
	if t.Source != nil && t.Source.Integrity == "conflicted" {
		return "source_identity_conflict"
	}
	if at != memoryTime(t.Time) || sender != t.Sender {
		return "event_projection_identity_mismatch"
	}
	return ""
}

const reviewableSource = `e.suppressed=0 AND NOT EXISTS (SELECT 1 FROM memory_blocks b WHERE b.scope=e.scope AND b.event_id=e.id)`
const sourceReviewed = `EXISTS(SELECT 1 FROM source_conflicts c WHERE c.scope=e.scope AND c.event_id=e.id AND c.reason='reviewed_source_identity_conflict')`

// CanReviewNativeSource checks the selected record before issuing any
// native read. A forgotten or manually quarantined record stays blocked.
func (s *Store) CanReviewNativeSource(ctx context.Context, item SourceAudit) bool {
	if item.Trace == "" || item.EventID == "" || item.Scope == "" || item.Reason != "source_identity_conflict" {
		return false
	}
	var payload []byte
	err := s.db.QueryRowContext(ctx, `SELECT e.payload FROM events e WHERE e.scope=? AND e.id=? AND e.trace=? AND e.revision=? AND e.hash=? AND e.role='user' AND `+reviewableSource+" AND NOT "+sourceReviewed, item.Scope, item.EventID, item.Trace, item.Revision, item.Hash).Scan(&payload)
	var t Turn
	return err == nil && json.Unmarshal(payload, &t) == nil && t.Source != nil && t.Source.Integrity == "conflicted" && t.Source.ServerID != "" && t.Source.InstanceID == s.SourceInstanceID()
}

type SourceReview struct {
	SourceAudit
	At       string `json:"at"`
	Sender   string `json:"sender"`
	Reviewed bool   `json:"reviewed"`
	Native   bool   `json:"native,omitempty"`
}
type SourceReviewPage struct {
	Items   []SourceReview `json:"items"`
	Scanned int            `json:"scanned"`
	Next    string         `json:"next,omitempty"`
}

// Review a page of source identities from this store only. Paging is by
// scanned event, so a clean page may still have a continuation. No original
// text, media or derived memories are returned for a conflicted event.
func (s *Store) ReviewScopeSources(ctx context.Context, scope, after string, limit int) (SourceReviewPage, error) {
	page := SourceReviewPage{Items: []SourceReview{}}
	if scope == "" || limit < 1 || s.db == nil {
		return page, errors.New("invalid source review")
	}
	query := `SELECT e.id,e.trace,e.at,e.sender,e.revision,e.hash,e.payload,` + sourceReviewed + ` FROM events e WHERE e.scope=? AND ` + reviewableSource
	args := []any{scope}
	if after != "" {
		var seq int64
		if err := s.db.QueryRowContext(ctx, `SELECT seq FROM events WHERE scope=? AND id=?`, scope, after).Scan(&seq); err != nil {
			return page, err
		}
		query += " AND (e.seq,e.id)>(?,?)"
		args = append(args, seq, after)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY e.seq,e.id", args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	last := ""
	for rows.Next() {
		if page.Scanned == limit {
			page.Next = last
			break
		}
		var item SourceReview
		var payload []byte
		if err = rows.Scan(&item.EventID, &item.Trace, &item.At, &item.Sender, &item.Revision, &item.Hash, &payload, &item.Reviewed); err != nil {
			return page, err
		}
		var turn Turn
		if err = json.Unmarshal(payload, &turn); err != nil {
			return page, err
		}
		last = item.EventID
		page.Scanned++
		item.Scope = scope
		item.Reason = sourceAuditReason(turn, item.At, item.Sender)
		item.Native = !item.Reviewed && turn.Role == "user" && turn.Source != nil && turn.Source.Integrity == "conflicted" && turn.Source.ServerID != "" && turn.Source.InstanceID == s.SourceInstanceID()
		if item.Reason != "" {
			page.Items = append(page.Items, item)
		}
	}
	return page, rows.Err()
}

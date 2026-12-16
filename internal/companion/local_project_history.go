package companion

import (
	"context"
	"encoding/json"
)

// LocalProjectBinding records enough provenance to check a retired task. It
// contains neither directory paths nor the request, file or response body.
type LocalProjectBinding struct {
	Grant, Owner, Caller, Revision, DirectoryVersion, Version, Binary string
	GrantsRevision                                                    uint64
	Writes                                                            []string
}

type HistoricalProjectTask struct {
	LocalToolOrigin
	Binding LocalProjectBinding
}

// Keep the original annotation immutable. A conflict is never an update.
func (s *Store) BindLocalProject(ctx context.Context, b LocalProjectBinding) error {
	if b.Grant == "" || b.Revision == "" || b.Owner == "" || b.Caller == "" || b.DirectoryVersion == "" || len(b.Writes) == 0 || b.Binary == "" {
		return ErrLocalConversationIdentity
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return ErrLocalRequestUnavailable
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO local_project_bindings(grant_key,owner,caller,approval,proof)
 VALUES(?,?,?,?,?) ON CONFLICT(grant_key) DO NOTHING`, b.Grant, b.Owner, b.Caller, b.Revision, data)
	if err != nil {
		return err
	}
	var ok bool
	if s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM local_project_bindings
 WHERE grant_key=? AND owner=? AND caller=? AND approval=? AND proof=?)`, b.Grant, b.Owner, b.Caller, b.Revision, data).Scan(&ok) != nil || !ok {
		return ErrLocalRequestUnavailable
	}
	return nil
}

// HistoricalProjectTasks only joins the original, still-visible request
// revision. Current grants are excluded even if another permission changed.
func (s *Store) HistoricalProjectTasks(ctx context.Context, in Input, tool, owner, caller, current, target string, before int64, limit int) ([]HistoricalProjectTask, error) {
	scope, err := localConversationScope(in)
	if err != nil || tool == "" || owner == "" || caller == "" || current == "" || before < 0 || limit <= 0 {
		return nil, ErrLocalConversationIdentity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, ErrLocalRequestUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.rowid,e.trace,c.call_key,c.target,e.at,c.grant_key,b.approval,b.proof
 FROM local_tool_checkpoints c JOIN events e ON c.event_id=e.id AND c.revision=e.revision
 JOIN local_project_bindings b ON b.grant_key=c.grant_key
 WHERE e.scope=? AND e.sender=? AND e.role='user' AND c.tool=? AND c.call_key!=''
 AND b.owner=? AND b.caller=? AND b.approval!=?
 AND (?='' OR c.target=?) AND (?=0 OR c.rowid<?) AND `+visibleLocalToolEvent+` ORDER BY c.rowid DESC LIMIT ?`,
		scope, in.Sender, tool, owner, caller, current, target, target, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []HistoricalProjectTask
	for rows.Next() {
		var task HistoricalProjectTask
		var grant, revision string
		var raw []byte
		if err = rows.Scan(&task.Row, &task.Trace, &task.Key, &task.Target, &task.At, &grant, &revision, &raw); err != nil {
			return nil, err
		}
		b := &task.Binding
		if json.Unmarshal(raw, b) != nil || b.Grant != grant || b.Revision != revision || b.Owner != owner || b.Caller != caller {
			return nil, ErrLocalRequestUnavailable
		}
		result = append(result, task)
	}
	return result, rows.Err()
}

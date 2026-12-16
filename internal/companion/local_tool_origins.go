package companion

import "context"

// LocalToolOrigin identifies a reserved effect, even while its caller is
// waiting for a reply. The query never reads message text or tool output.
type LocalToolOrigin struct {
	Row                    int64
	Trace, Key, Target, At string
	Recorded               bool
}

// LocalToolOrigins reads only the current, visible revision in one owner
// conversation. Target selects an exact reference; before pages newest first.
func (s *Store) LocalToolOrigins(ctx context.Context, in Input, tool, grant, target string, before int64, limit int) ([]LocalToolOrigin, error) {
	scope, err := localConversationScope(in)
	if err != nil || tool == "" || grant == "" || before < 0 || limit <= 0 {
		return nil, ErrLocalConversationIdentity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, ErrLocalRequestUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.rowid,e.trace,c.call_key,c.target,e.at,c.result!=''
 FROM local_tool_checkpoints c JOIN events e ON c.event_id=e.id AND c.revision=e.revision
 WHERE e.scope=? AND e.sender=? AND e.role='user' AND c.tool=? AND c.grant_key=? AND c.call_key!=''
 AND (?='' OR c.target=?) AND (?=0 OR c.rowid<?) AND `+visibleLocalToolEvent+
		` ORDER BY c.rowid DESC LIMIT ?`, scope, in.Sender, tool, grant, target, target, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []LocalToolOrigin
	for rows.Next() {
		var x LocalToolOrigin
		if err = rows.Scan(&x.Row, &x.Trace, &x.Key, &x.Target, &x.At, &x.Recorded); err != nil {
			return nil, err
		}
		result = append(result, x)
	}
	return result, rows.Err()
}

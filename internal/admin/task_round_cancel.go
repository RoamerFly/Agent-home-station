package admin

import (
	"context"
	"time"
)

// A task cancellation closes its existing attempts; it never submits or
// withdraws a message. Accepted receipts and the activity journal survive.
func (m *Manager) closeCancelledTaskRounds(ctx context.Context, task agentTask) error {
	s := &Server{manager: m}
	in := roundActionRequest{ThreadID: task.Thread, MessageID: task.OriginTrace, TaskID: task.ID}
	if err := s.stopRound(ctx, in, ""); err != nil {
		return err
	}
	if task.Reminder != nil && task.Reminder.FollowUpTaskID != "" {
		if child, ok := m.agent.lookupTask(task.Reminder.FollowUpTaskID, task.Account, ""); ok {
			childIn := roundActionRequest{ThreadID: child.Thread, MessageID: child.OriginTrace, TaskID: child.ID}
			if err := s.stopRound(ctx, childIn, ""); err != nil {
				return err
			}
			s.recordClosedRoundAttempts(childIn, "task_cancelled")
		}
	}
	s.recordClosedRoundAttempts(in, "task_cancelled")
	return nil
}

// Background callbacks must not keep an actor plan alive after cancellation.
func (m *Manager) finishTaskCancellation(ctx context.Context, task agentTask) error {
	m.stopProcessTask(task)
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return m.closeCancelledTaskRounds(bounded, task)
}

package bot

import (
	"context"
	"errors"
	"time"
	"wechat-bot/internal/companion"
)

// A fixed workflow has its own submission ledger. Carry a diagnostic to the
// task finalizer without promoting a silent decision to successful delivery.
func taskOutcome(in companion.Input, d companion.Decision) string {
	if in.ScheduledWorkflow != "" && d.Reason != "" {
		return d.Reason
	}
	return d.Action
}

func (w *Worker) finishAgentTask(in companion.Input, outcome string) {
	if w.config.AgentTaskDone == nil {
		return
	}
	if err := w.config.AgentTaskDone(in, outcome); err != nil {
		w.persistErr = errors.Join(w.persistErr, err)
		w.config.Log("agent_task_completion_save_failed")
	}
}

func (w *Worker) taskActive(in companion.Input) bool {
	if w.config.DeliveryCancelled != nil {
		cancelled, err := w.config.DeliveryCancelled(in)
		if err != nil {
			w.persistErr = err
			return false
		}
		if cancelled {
			return false
		}
	}
	return in.TaskID == "" || w.config.AgentTaskActive == nil || w.config.AgentTaskActive(in)
}

func (w *Worker) tickAgentTask(ctx context.Context) bool {
	c, ok := w.model.(*companion.Engine)
	if !ok || w.runtime == nil || w.config.AgentTask == nil || w.draining() {
		return false
	}
	in, err := w.config.AgentTask(time.Now(), func(thread string) bool {
		return w.generation != nil && w.generation.jobs[thread] != nil || w.pendingConversationThread(thread)
	})
	if err != nil {
		w.config.Log("agent_task_schedule_failed")
		return false
	}
	if in == nil {
		return false
	}
	if w.inputRoundClosed(*in) {
		w.finishAgentTask(*in, "manual_completion")
		return false
	}
	if !w.allowed[in.Thread] {
		allowed := false
		if w.config.AuthorizeThread != nil && !notificationThread(w.config.Channel, in.Thread) {
			var e error
			allowed, e = w.config.AuthorizeThread(ctx, in.Thread)
			allowed = allowed && e == nil
		}
		if !allowed {
			if in.ScheduledWorkflow != "" {
				w.finishAgentTask(*in, "scheduled_workflow_thread_denied")
			}
			return false
		}
		w.allowed[in.Thread] = true
	}
	in.PersonaOverride = w.config.GroupRules[in.Thread].Persona
	w.activity(Record{Event: "agent_task_started", Category: "decision", ThreadID: in.Thread, MessageID: in.TraceID, Status: "running", Reason: "persistent_task_continuation", Origin: "agent"})
	outcome := w.respondCharacter(ctx, c, *in)
	if w.generation == nil && outcome != "retrying_model" {
		if outcome == "" {
			outcome = "synchronous_round_finished"
		}
		w.finishAgentTask(*in, outcome)
	}
	return true
}

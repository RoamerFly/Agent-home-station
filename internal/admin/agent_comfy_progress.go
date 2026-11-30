package admin

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"wechat-bot/internal/mcptools"
)

// The most recent job observation is authoritative for a task. A successful
// render poll can stay in_progress for many minutes without yielding new bytes.
func (t agentTask) waitingForComfyJob() bool {
	return t.runningComfyJobID() != ""
}

type comfyPollReceipt struct {
	JobID               string        `json:"job_id"`
	State               string        `json:"state"`
	Reason              string        `json:"reason,omitempty"`
	BackendState        string        `json:"backend_state,omitempty"`
	ProgressUnavailable string        `json:"progress_unavailable,omitempty"`
	PollInterval        time.Duration `json:"poll_interval_ns,omitempty"`
}

func (t agentTask) runningComfyJobID() string {
	receipt := t.comfyJobReceipt()
	if receipt.active() {
		return receipt.JobID
	}
	return ""
}

func (t agentTask) comfyJobIDToPoll() string {
	receipt := t.comfyJobReceipt()
	// Older builds saved an unverified "running" result. Recheck that job
	// through the host before handing the task back to the model.
	if receipt.active() || receipt.State == "running" || receipt.State == "outcome_unknown" || receipt.State == "needs_review" || receipt.State == "cancelling" {
		return receipt.JobID
	}
	return ""
}

func (r comfyPollReceipt) active() bool {
	return r.ProgressUnavailable == "" && (r.State == "running" || r.State == "queued" || r.State == "finalizing" ||
		r.State == "cancelling" && (r.BackendState == "in_progress" || r.BackendState == "pending"))
}

func (t agentTask) comfyJobReceipt() comfyPollReceipt {
	var bound comfyPollReceipt
	for _, action := range t.Actions {
		if action.Tool != "station_comfy" {
			continue
		}
		var input struct {
			Action    string `json:"action"`
			JobID     string `json:"job_id"`
			JobAction string `json:"job_action"`
		}
		if action.ComfyRun {
			input.Action = "run"
		} else if json.Unmarshal([]byte(action.Arguments), &input) != nil {
			continue
		}
		if input.Action != "job" && input.Action != "status" && input.Action != "run" {
			continue
		}
		if !t.CorrectionAt.IsZero() && (!action.At.After(t.CorrectionAt) || !t.CorrectionWorkStartedAt.After(t.CorrectionAt)) {
			continue
		}
		var result comfyPollReceipt
		if json.Unmarshal([]byte(action.Result), &result) != nil || result.JobID == "" || input.JobID != "" && result.JobID != input.JobID || action.State != result.State {
			continue
		}
		if input.Action == "run" || bound.JobID == "" || bound.JobID == result.JobID {
			bound = result
		}
	}
	return bound
}

func (p *permittedTools) observeComfyJob(action, requestedID string, result json.RawMessage) {
	var receipt comfyPollReceipt
	if json.Unmarshal(result, &receipt) != nil || len(receipt.JobID) != 64 || !validID(receipt.JobID) ||
		receipt.State == "" || requestedID != "" && requestedID != receipt.JobID {
		return
	}
	args, _ := json.Marshal(map[string]string{"action": action, "job_id": receipt.JobID})
	compact, _ := json.Marshal(receipt)
	p.comfyObservation = taskAction{Tool: "station_comfy", Arguments: string(args), Result: string(compact), State: receipt.State, At: time.Now().UTC()}
}

func (p *permittedTools) progressOnlyRequest() bool {
	if p.trace.BackgroundResult || p.trace.OriginalText == nil {
		return false
	}
	text := strings.TrimFunc(strings.ToLower(*p.trace.OriginalText), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	switch text {
	case "进度", "进度如何", "进度怎么样", "进度呢", "现在进度如何", "现在进度怎么样", "现在什么进度", "到哪一步了", "现在到哪一步了", "做完了吗", "好了没", "好了吗", "生成好了吗", "跑完了吗", "还在跑吗", "还要多久", "status", "progress", "any update":
		return true
	}
	return false
}

func (a *agentControl) findComfyFollowUp(candidate agentTask) (agentTask, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	task, ok := a.findComfyFollowUpLocked(candidate)
	return copyTask(task), ok
}

func (a *agentControl) findComfyFollowUpLocked(candidate agentTask) (agentTask, bool) {
	jobID := candidate.comfyJobReceipt().JobID
	if jobID == "" || candidate.Reminder != nil || candidate.PluginJob != nil {
		return agentTask{}, false
	}
	var original agentTask
	for _, current := range a.data.Tasks {
		if current.Account != candidate.Account || current.Sender != candidate.Sender ||
			taskSourceThread(current) != taskSourceThread(candidate) || taskDeliveryThread(current) != taskDeliveryThread(candidate) ||
			current.Reminder != nil || current.PluginJob != nil ||
			(!unfinishedExecutionTask(current.State) && current.State != "needs_review") ||
			current.comfyJobReceipt().JobID != jobID {
			continue
		}
		if original.ID == "" || current.Actions[0].At.Before(original.Actions[0].At) ||
			current.Actions[0].At.Equal(original.Actions[0].At) && current.ID < original.ID {
			original = current
		}
	}
	return original, original.ID != ""
}

// Persist only a changed receipt. A correction, cancellation or newer job
// arriving during the network read keeps ownership of the task.
func (a *agentControl) finishComfyPoll(snapshot agentTask, jobID string, args json.RawMessage, result string, pollErr error, now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.data.Tasks[snapshot.ID]
	if !ok || t.State != "waiting" || !t.Updated.Equal(snapshot.Updated) || t.comfyJobIDToPoll() != jobID {
		return nil
	}
	old := copyTask(t)
	last := old.comfyJobReceipt()
	delay := t.Next.Sub(t.Updated)
	if last.PollInterval > 0 {
		delay = last.PollInterval
	}
	if delay <= 0 {
		delay = time.Minute
	}
	var receipt comfyPollReceipt
	valid := pollErr == nil && json.Unmarshal([]byte(result), &receipt) == nil && receipt.JobID == jobID && receipt.State != ""
	if valid && receipt.active() {
		t.Next = now.Add(delay)
		if last.State == "outcome_unknown" {
			// Clear the one-shot retry marker after a verified recovery.
			compact, _ := json.Marshal(receipt)
			t.Actions = append(t.Actions, taskAction{Tool: "station_comfy", Arguments: string(args), Result: string(compact), State: receipt.State, At: now})
		}
	} else {
		state := receipt.State
		if !valid {
			state = "outcome_unknown"
			failure := "original_job_status_unavailable"
			if pollErr != nil {
				failure = logText(mcptools.FailureDescription(pollErr), 500)
			}
			compact, _ := json.Marshal(comfyPollReceipt{JobID: jobID, State: state, Reason: failure, PollInterval: delay})
			result = string(compact)
		}
		entry := taskAction{Tool: "station_comfy", Arguments: string(args), Result: logText(result, 2200), State: state, At: now}
		t.Actions = append(t.Actions, entry)
		t.Next = now
		if !valid && last.State != "outcome_unknown" {
			t.Next = now.Add(15 * time.Second)
		} else if !valid || receipt.State == "needs_review" {
			t.State, t.Next = "needs_review", time.Time{}
			t.LastResult = "原 ComfyUI 作业状态：" + state
			if valid && receipt.Reason != "" {
				t.LastResult += "（" + receipt.Reason + "）"
			}
		}
	}
	if len(t.Actions) > 24 {
		t.Actions = t.Actions[len(t.Actions)-24:]
	}
	t.Updated = now
	a.data.Tasks[t.ID] = t
	if err := a.persist(); err != nil {
		a.data.Tasks[t.ID] = old
		return err
	}
	return nil
}

package admin

func (task agentTask) hasMusicRecord() bool {
	return task.MusicJob != "" || task.MusicSpec != nil || task.MusicResources != "" || task.MusicTitle != "" || task.MusicKind != ""
}

// Project before title matching and pagination. A group progress check must
// never return the raw task ID, a recipe, a checkpoint or a delivery receipt.
func (p *permittedTools) visibleTaskRecord(task agentTask) (agentTask, bool) {
	if task.ProcessID != "" {
		return modelTaskView(task), p.canAccessProcessTask(task)
	}
	if task.PluginJob != nil {
		return modelTaskView(task), p.canAccessPluginTask(task)
	}
	if !task.hasMusicRecord() {
		return task, true
	}
	if task.Account != p.trace.Account || p.trace.Sender == "" || task.Thread == "" || p.manager.validateTaskSource(task) != nil {
		return agentTask{}, false
	}
	for _, thread := range []string{task.Thread, task.RequestThread, taskSourceThread(task), taskDeliveryThread(task)} {
		if thread != "" && !p.conversationReadAllowed(thread) {
			return agentTask{}, false
		}
	}
	if task.Sender != "" && (task.Sender == p.trace.Sender || p.privileged()) && (p.trace.TaskID == "" || p.trace.TaskID == task.ID) {
		return task, true
	}
	if task.Thread != p.trace.Thread || !validID(task.MusicJob) || task.State == "cancelled" {
		return agentTask{}, false
	}
	return agentTask{MusicJob: task.MusicJob, State: task.State}, true
}

func (p *permittedTools) canEditTaskRecord(task agentTask) bool {
	if task.ProcessID != "" {
		return p.canAccessProcessTask(task)
	}
	if task.PluginJob != nil {
		return p.canAccessPluginTask(task)
	}
	if !task.hasMusicRecord() {
		return true
	}
	view, ok := p.visibleTaskRecord(task)
	return ok && view.ID != "" && task.Sender == p.trace.Sender
}

func taskListItems(tasks []agentTask) []any {
	items := make([]any, 0, len(tasks))
	for _, task := range tasks {
		if task.ID == "" && task.MusicJob != "" {
			items = append(items, task.musicProgressView())
		} else {
			items = append(items, task)
		}
	}
	return items
}

func (task agentTask) musicProgressView() map[string]any {
	return map[string]any{"music_job": task.MusicJob, "state": task.State}
}

package station

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/websession"
)

const projectTasksRoute = "/api/local/project-tools/project-development/tasks"

type projectTaskCommand struct {
	ID          string `json:"task_id,omitempty"`
	Action      string `json:"action,omitempty"`
	PageBytes   *int64 `json:"page_bytes,omitempty"`
	PageEntries *int   `json:"page_entries,omitempty"`
}

func (t *localToolSet) canControlProject() bool {
	return t.nativeWritable() && t.native.approval.Build.supportsTaskControl()
}

func (b projectBuild) supportsTaskControl() bool {
	return b.CanWrite && pluginhost.DependencyCompatible(">=0.1.17 <0.2.0", b.Version)
}

func (t *localToolSet) projectOrigins(ctx context.Context, id string, before int64, limit int) ([]companion.LocalToolOrigin, error) {
	if t.store == nil || !t.nativeWritable() || t.access == nil {
		return nil, errDirectoryDenied
	}
	in := companion.Input{Channel: companion.LocalChannel, Account: t.access.fishID, Sender: t.access.ownerID, Thread: t.threadID}
	grant := t.nativeGrantKey()
	records, err := t.store.LocalToolOrigins(ctx, in, nativeChangeName, grant, id, before, limit)
	if err != nil {
		return nil, errDirectoryDenied
	}
	for _, r := range records {
		if r.Trace == "" || r.Target != localCheckpointKey(grant, r.Trace, r.Key) {
			return nil, errDirectoryDenied
		}
	}
	return records, nil
}

func (t *localToolSet) projectTaskVisible(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	records, err := t.projectOrigins(ctx, id, 0, 2)
	return err == nil && len(records) == 1
}

// The owner can reach a reserved operation while the original chat request
// is still blocked on the CLI. Controls only use the existing task reference.
func (h *localChatService) projectTaskRoutes(s *websession.Store, mux *http.ServeMux) {
	h.retiredProjectRoutes(s, mux)
	mux.HandleFunc("POST "+projectTasksRoute, h.protectChat(s, func(w http.ResponseWriter, r *http.Request, live func() bool) {
		var input struct {
			Caller   string `json:"caller"`
			Revision string `json:"revision"`
			Cursor   string `json:"cursor,omitempty"`
			Limit    *int   `json:"limit,omitempty"`
			Output   *struct {
				Stream    string `json:"stream"`
				Offset    int64  `json:"offset"`
				PageBytes *int64 `json:"page_bytes,omitempty"`
				Encoding  string `json:"encoding,omitempty"`
			} `json:"output,omitempty"`
			projectTaskCommand
		}
		if !websession.Decode(w, r, &input) {
			return
		}
		unavailable := func() { websession.Fail(w, 409, "任务或授权已变化，请刷新并核对入口。") }
		store, in, err := h.conversation()
		if err != nil || !live() {
			unavailable()
			return
		}
		if input.Caller != "station" {
			in.Thread = companion.LocalCreatorThread(in.Sender, input.Caller)
			if in.Thread == "" {
				unavailable()
				return
			}
		}
		in.TraceID = "owner-project-control"
		t := h.tools(store, in)
		t.run = companion.NewGuardedToolRun(func(ctx context.Context) error {
			if !live() {
				return errDirectoryDenied
			}
			return ctx.Err()
		})
		t.bindNativeProject(live)
		if !t.nativeWritable() || input.Revision != t.native.approval.Revision || t.native.caller != input.Caller {
			unavailable()
			return
		}
		// Only the original chat flow can reserve a new copy mutation.
		if input.Action == "continue_copy" || input.Action == "abort_copy" || input.PageBytes != nil || input.PageEntries != nil || (input.Output != nil) != (input.Action == "output") {
			unavailable()
			return
		}
		if input.Action == "list" && input.ID == "" {
			before, limit, fetch, valid := taskRange(input.Cursor, input.Limit)
			if !valid {
				websession.Fail(w, 400, "分页参数无效")
				return
			}
			if _, _, err = t.nativeAccess(r.Context()); err != nil {
				unavailable()
				return
			}
			records, err := t.projectOrigins(r.Context(), "", before, fetch)
			if err != nil {
				unavailable()
				return
			}
			next := ""
			if len(records) > limit {
				records = records[:limit]
				next = strconv.FormatInt(records[limit-1].Row, 10)
			}
			items := make([]map[string]any, 0, len(records))
			for _, item := range records {
				items = append(items, map[string]any{"task_id": item.Target, "recorded": item.Recorded, "at": item.At})
			}
			if _, _, err = t.nativeAccess(r.Context()); err != nil || !live() {
				unavailable()
				return
			}
			websession.Respond(w, 200, map[string]any{"items": items, "next_cursor": next, "limit": limit})
			return
		}
		if input.Cursor != "" || input.Limit != nil || !t.projectTaskVisible(r.Context(), input.ID) {
			unavailable()
			return
		}
		if o := input.Output; o != nil {
			params := map[string]any{"process_task": input.ID, "stream": o.Stream, "offset": o.Offset, "encoding": o.Encoding}
			if o.PageBytes != nil {
				params["page_bytes"] = *o.PageBytes
			}
			raw, _ := json.Marshal(map[string]any{"operation": projecttask.ProcessRead, "parameters": params})
			reply, err := t.callNativeProject(r.Context(), raw)
			var page projecttask.QueryReply
			if err != nil || tooltask.Decode([]byte(reply), &page) != nil || (page.State != "completed" && page.State != "partial") || !live() {
				unavailable()
				return
			}
			websession.Respond(w, 200, map[string]any{"result": page.Result, "continuation": page.Continuation})
			return
		}
		raw, _ := json.Marshal(input.projectTaskCommand)
		reply, err := t.callNativeChange(r.Context(), nativeTaskName, raw)
		if err != nil || !live() {
			unavailable()
			return
		}
		var receipt tooltask.Receipt
		if tooltask.Decode([]byte(reply), &receipt) != nil {
			unavailable()
			return
		}
		websession.Respond(w, 200, receipt)
	}))
}

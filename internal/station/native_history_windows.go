package station

import (
	"context"
	"math"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/websession"
)

const retiredProjectRoute = projectTasksRoute + "/history"

func projectBinding(a projectApproval, caller, thread string, grants uint64) companion.LocalProjectBinding {
	b := companion.LocalProjectBinding{Owner: a.Owner, Caller: caller, Revision: a.Revision, DirectoryVersion: a.Targets[caller], Binary: strings.ToLower(a.Build.Binary), Version: a.Build.Version, GrantsRevision: grants, Writes: a.Writes[caller]}
	b.Grant = projectGrantKey(b, thread)
	return b
}

func projectGrantKey(b companion.LocalProjectBinding, thread string) string {
	return localCheckpointKey("project-workspace-v1", b.Caller, thread, b.Owner, b.Revision, b.DirectoryVersion, b.GrantsRevision)
}

// Older stations had a checkpoint but no binding table. On retirement only
// index an exact match to a still-visible source. Never obstruct revocation
// when legacy provenance is unavailable.
func (s *localProjectTools) indexLegacyProject(ctx context.Context, old projectApproval) {
	if len(old.Writes) == 0 || s.conversation == nil {
		return
	}
	if _, owner := s.projectOwner(); owner == "" || owner != old.Owner {
		return
	}
	store, in, err := s.conversation()
	if err != nil {
		return
	}
	for caller := range old.Writes {
		if caller == "wechat" {
			continue
		}
		origin := in
		if caller != "station" {
			origin.Thread = companion.LocalCreatorThread(in.Sender, caller)
		}
		if origin.Thread == "" {
			continue
		}
		b := projectBinding(old, caller, origin.Thread, s.grants.View().Revision)
		records, err := store.LocalToolOrigins(ctx, origin, nativeChangeName, b.Grant, "", 0, 1)
		if err == nil && len(records) == 1 && records[0].Target == localCheckpointKey(b.Grant, records[0].Trace, records[0].Key) {
			_ = store.BindLocalProject(ctx, b)
		}
	}
}

func taskRange(cursor string, size *int) (before int64, limit, fetch int, ok bool) {
	limit = 10
	if size != nil {
		limit = *size
	}
	if cursor != "" {
		var err error
		before, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || before <= 0 {
			return
		}
	}
	if limit <= 0 {
		return
	}
	fetch = limit
	if fetch < math.MaxInt {
		fetch++
	}
	return before, limit, fetch, true
}

func (h *localChatService) retiredProjectRoutes(s *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("POST "+retiredProjectRoute, h.protectChat(s, func(w http.ResponseWriter, r *http.Request, live func() bool) {
		var input struct {
			Caller       string `json:"caller"`
			Revision     string `json:"revision"`
			Action       string `json:"action"`
			ID           string `json:"task_id,omitempty"`
			Confirmation string `json:"confirmation,omitempty"`
			Cursor       string `json:"cursor,omitempty"`
			Limit        *int   `json:"limit,omitempty"`
		}
		if !websession.Decode(w, r, &input) {
			return
		}
		unavailable := func() { websession.Fail(w, 409, "旧任务或暂存状态已变化，请重新查询。") }
		ctx := r.Context()
		store, in, err := h.conversation()
		login, _, ok := s.Lookup(r)
		if err != nil || !ok || input.Revision == "" {
			unavailable()
			return
		}
		if input.Caller != "station" {
			in.Thread = companion.LocalCreatorThread(in.Sender, input.Caller)
		}
		tools := h.projectTools
		_, owner := tools.projectOwner()
		grants := tools.grants.View().Revision
		current := func() bool {
			a, e := tools.readProjectApproval()
			access, key := tools.projectOwner()
			return e == nil && a.Revision == input.Revision && owner != "" && key == owner && access != nil && access.matches(in.Account, in.Sender) && tools.grants.View().Revision == grants && live()
		}
		if in.Thread == "" || !current() {
			unavailable()
			return
		}
		records := func(id string, before int64, fetch int) ([]companion.HistoricalProjectTask, error) {
			rows, e := store.HistoricalProjectTasks(ctx, in, nativeChangeName, owner, input.Caller, input.Revision, id, before, fetch)
			if e != nil {
				return nil, e
			}
			for _, row := range rows {
				b := row.Binding
				if row.Trace == "" || b.Revision == "" || b.Grant != projectGrantKey(b, in.Thread) || row.Target != localCheckpointKey(b.Grant, row.Trace, row.Key) {
					return nil, errDirectoryDenied
				}
			}
			return rows, nil
		}
		if input.Action == "list" && input.ID == "" && input.Confirmation == "" {
			before, limit, fetch, valid := taskRange(input.Cursor, input.Limit)
			if !valid {
				websession.Fail(w, 400, "分页参数无效")
				return
			}
			rows, e := records(input.ID, before, fetch)
			if e != nil || !current() {
				unavailable()
				return
			}
			next := ""
			if len(rows) > limit {
				rows = rows[:limit]
				next = strconv.FormatInt(rows[limit-1].Row, 10)
			}
			items := make([]map[string]any, 0, len(rows))
			for _, row := range rows {
				items = append(items, map[string]any{"task_id": row.Target, "at": row.At, "version": row.Binding.Version})
			}
			websession.Respond(w, 200, map[string]any{"items": items, "limit": limit, "next_cursor": next})
			return
		}
		if len(input.ID) != 64 || input.Cursor != "" || input.Limit != nil ||
			!(input.Action == "preview" && input.Confirmation == "" || input.Action == "cleanup" && len(input.Confirmation) == 64) {
			unavailable()
			return
		}
		rows, e := records(input.ID, 0, 2)
		if e != nil || len(rows) != 1 {
			unavailable()
			return
		}
		original := rows[0]
		b := original.Binding
		access := tools.projectAccess(projectApproval{Owner: owner, Revision: b.Revision}, input.Caller)
		rights := []string{"list", "read", "search"}
		for _, op := range b.Writes {
			if projectWriteRights[op] == "" {
				unavailable()
				return
			}
			rights = append(rights, stationRight(b.Version, op))
		}
		source := projecttask.RetiredSource{TaskID: original.Target, Binary: b.Binary, DirectoryVersion: b.DirectoryVersion, Operations: rights,
			Scope: localCheckpointKey("owner-review-v1", login, input.Revision, grants, b.Grant, original.Target)}
		visible := func() bool {
			now, e := records(input.ID, 0, 2)
			return e == nil && len(now) == 1 && reflect.DeepEqual(now[0], original) && current()
		}
		// Do not block a new decision during hashing. Hold the approval lock
		// from the last check until the pinned payload is closed.
		var unlock func()
		defer func() {
			if unlock != nil {
				unlock()
			}
		}()
		view, e := access.ReviewRetired(ctx, source, input.Confirmation, func(operation, key string, committing bool) bool {
			if original.Key != localCheckpointKey(nativeChangeName, key) || !slices.Contains(projectChangeOps(b.Writes), operation) {
				return false
			}
			if committing && unlock == nil {
				var err error
				unlock, err = hostfile.Lock(tools.approvalPath() + ".lock")
				if err != nil {
					return false
				}
			}
			return visible()
		})
		if e != nil || !visible() {
			unavailable()
			return
		}
		if view.Permanent {
			if view.Operation != "server_delete" || !permitsPurge(b.Writes, view.Directory == nil, view.Directory != nil && view.Directory.Recursive) {
				unavailable()
				return
			}
		} else if view.Directory != nil {
			op := strings.TrimPrefix(view.Operation, "server_") + "_directory"
			if !slices.Contains(b.Writes, op) || view.Directory.Recursive && !slices.Contains(b.Writes, "recursive") {
				unavailable()
				return
			}
		} else if !slices.Contains(b.Writes, view.Operation) {
			unavailable()
			return
		}
		// Only this owner session may locate a verified copy after revocation.
		// Neither a task receipt nor a model response carries the vault path.
		result := struct {
			projecttask.RetiredTask
			Backup  map[string]any `json:"backup,omitempty"`
			Initial string         `json:"initial_task_id,omitempty"`
		}{RetiredTask: view}
		if id := view.InitialCopy; id != "" && id != input.ID {
			first, e := records(id, 0, 2)
			if e == nil && len(first) == 1 && first[0].Target == id && reflect.DeepEqual(first[0].Binding, b) {
				result.Initial = id
			}
			if !visible() {
				unavailable()
				return
			}
		}
		if !view.Permanent && view.Operation == "server_delete" && view.State == "completed" {
			if copy, err := access.InspectTrash(ctx, original.Target); err == nil && copy.Root == "projects" && copy.Path == view.Path {
				rel, err := filepath.Rel(tools.home.dataDir, filepath.Join(access.State, copy.Copy))
				if err == nil && filepath.IsLocal(rel) {
					result.Backup = map[string]any{"directory": copy.Directory, "relative_to_data": rel, "bytes": copy.Bytes, "sha256": copy.SHA256}
				}
			}
			if !visible() {
				unavailable()
				return
			}
		}
		websession.Respond(w, 200, result)
	}))
}

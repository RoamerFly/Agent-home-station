package assistant

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
)

// Keep a separate local owner index. Neither raw file contents nor generated
// text enter this record. An interrupted call stays visibly unconfirmed.
type projectEntry struct {
	Cleared   bool                           `json:"cleared,omitempty"`
	Stage     string                         `json:"stage,omitempty"`
	Probe     bool                           `json:"probe,omitempty"`
	Progress  *tooltask.Progress             `json:"progress,omitempty"`
	Task      string                         `json:"task"`
	Time      time.Time                      `json:"time"`
	Operation string                         `json:"operation"`
	Directory *projectbridge.DirectoryRecord `json:"directory,omitempty"`
	Path      string                         `json:"path"`
	Source    string                         `json:"source,omitempty"`
	State     string                         `json:"state"`
	Error     string                         `json:"error,omitempty"`
	Digest    string                         `json:"sha256,omitempty"`
	Grant     string                         `json:"grant"`
}

func (s *Store) logProjectChange(g projectGrant, req tooltask.Request, r *tooltask.Receipt) error {
	var in struct {
		Path, Source string
		Directory    *projectbridge.DirectoryRecord
	}
	if json.Unmarshal(req.Parameters, &in) != nil || g.History == "" {
		return errProjectChanged
	}
	var rows []projectEntry
	return s.record(g.History, &rows, func() error {
		i := slices.IndexFunc(rows, func(row projectEntry) bool { return row.Task == req.TaskID })
		if i < 0 {
			rows = append(rows, projectEntry{Task: req.TaskID, Time: time.Now().UTC(), Operation: req.Operation, Stage: projectbridge.StagingID(req), Probe: projectbridge.ProgressProbe(req), Directory: in.Directory, Path: in.Path, Source: in.Source, State: "pending", Grant: g.ID})
			i = len(rows) - 1
		}
		row := &rows[i]
		if row.Grant != g.ID || row.Operation != req.Operation || row.Path != in.Path || row.Source != in.Source {
			return errConflict
		}
		if r != nil && row.State != "completed" {
			if r.Progress.Unit != "" {
				row.Progress = &r.Progress
			}
			row.State, row.Error = r.State, r.ErrorCode
			if len(r.Artifacts) > 0 {
				row.Digest = r.Artifacts[0].SHA256
			}
		}
		return nil
	})
}

func (s *Store) projectRecords(file, before, live string) (any, error) {
	var rows []projectEntry
	if err := s.record(file, &rows, nil); err != nil {
		return nil, err
	}
	end := len(rows)
	if before != "" {
		end = slices.IndexFunc(rows, func(row projectEntry) bool { return row.Task == before })
		if end < 0 {
			return nil, errors.New("记录已变化，请重新查看")
		}
	}
	start := max(0, end-25)
	page := rows[start:end]
	slices.Reverse(page)
	next := ""
	if start > 0 {
		next = page[len(page)-1].Task
	}
	closed := map[string]bool{}
	for _, row := range rows {
		if row.Stage != "" && (row.State == "completed" || row.State == "cancelled") {
			closed[row.Stage] = true
		}
	}
	visible := map[string]bool{}
	for _, row := range page {
		if closed[row.Task] {
			visible[row.Task] = true
		}
	}
	return map[string]any{"items": page, "before": next, "live": live, "closed": visible}, nil
}

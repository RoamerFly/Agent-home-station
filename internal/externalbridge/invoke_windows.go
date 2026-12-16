package externalbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
	"wechat-bot/internal/componentactivity"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/strictjson"
)

const Name = "registered_external"

func (g Grant) SessionTool(root string) mcptools.Tool {
	if g.Check(root) == nil {
		return g.ModelTool()
	}
	actions := []string{"jobs", "poll"}
	for _, v := range g.Entries {
		if v.Action == "start" && v.Cancel {
			actions = append(actions, "cancel")
			break
		}
	}
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{
		"action": map[string]any{"type": "string", "enum": actions}, "task_id": map[string]string{"type": "string"}},
		"required": []string{"action"}, "additionalProperties": false})
	return mcptools.Tool{Name: Name, Description: "外部工具已停用。仅可用 jobs 查询本次授权的已有任务，按原编号 poll 或请求 cancel，不可新提交。", InputSchema: schema}
}

func (g Grant) ModelTool() mcptools.Tool {
	actions := []string{"list"}
	var ids []string
	jobs, cancel := false, false
	for _, v := range g.Entries {
		ids = append(ids, v.ID)
		if !slices.Contains(actions, v.Action) {
			actions = append(actions, v.Action)
		}
		jobs = jobs || v.Action == "start"
		cancel = cancel || v.Cancel
	}
	if jobs {
		actions = append(actions, "jobs", "poll")
	}
	if cancel {
		actions = append(actions, "cancel")
	}
	props := map[string]any{
		"action":    map[string]any{"type": "string", "enum": actions},
		"id":        map[string]any{"type": "string", "enum": ids, "description": "list 中的登记工具编号"},
		"arguments": map[string]string{"type": "object", "description": "按所选工具 input_schema 填写，不含凭据"},
	}
	if jobs {
		props["task_id"] = map[string]string{"type": "string", "description": "poll 或 cancel 使用本地任务编号"}
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": []string{"action"}, "additionalProperties": false})
	return mcptools.Tool{Name: Name, Description: "已批准的外部文本工具。先 list 核对参数，仅按本人明确要求传入 id 和 arguments。call 或 mcp-call 单次调用，start 单次提交，jobs 查本人记录，poll 查一次状态，cancel 后再查。可能计费或写入外部系统。回执不明禁止自动重试。", InputSchema: b}
}

// The containing application encrypts these records under its own user,
// login and AI source. Tickets and provider IDs never appear in model input.
type Job struct {
	ID        string    `json:"task_id"`
	Entry     string    `json:"id"`
	State     string    `json:"state"`
	Created   time.Time `json:"created"`
	CanCancel bool      `json:"can_cancel"`
}
type Record struct {
	Job
	Binding string
	Ticket  json.RawMessage
	Text    string
}
type Ledger func(update func(*[]Record) error) ([]Record, error)

func (g Grant) binding() string {
	b, _ := json.Marshal([]string{g.File, g.Digest, g.Program.Descriptor, g.Program.Python})
	return digest(b)
}
func (g Grant) find(id string) (Entry, bool) {
	for _, v := range g.Entries {
		if v.ID == id {
			return v, true
		}
	}
	return Entry{}, false
}
func (g Grant) jobs(store Ledger) ([]Record, error) {
	release, err := componentactivity.Lock(g.Program.Directory)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, e := store(nil)
	if e != nil {
		return nil, e
	}
	var out []Record
	bind := g.binding()
	for i := len(rows) - 1; i >= 0; i-- {
		v := rows[i]
		if entry, ok := g.find(v.Entry); ok && v.Binding == bind {
			if entry.Action == "start" && len(v.Ticket) > 0 && string(v.Ticket) != "null" {
				switch v.State {
				case "completed", "failed", "cancelled", "not_accepted", "not_started":
				default:
					if err := componentactivity.RestorePending(g.Program.Directory, v.Binding, v.ID); err != nil {
						return nil, err
					}
				}
			}
			out = append(out, v)
		}
	}
	return out, nil
}
func write(store Ledger, r Record, create bool) error {
	_, e := store(func(rows *[]Record) error {
		for i, v := range *rows {
			if v.ID == r.ID && v.Binding == r.Binding {
				if create {
					return errors.New("该请求已有记录，请核对原结果，禁止重复提交")
				}
				if v.State == "completed" || v.State == "failed" {
					return errors.New("任务已结束，请查询原记录")
				}
				(*rows)[i] = r
				return nil
			}
		}
		if !create {
			return ErrAccess
		}
		*rows = append(*rows, r)
		return nil
	})
	return e
}

type request struct {
	Action string          `json:"action"`
	ID     string          `json:"id"`
	Args   json.RawMessage `json:"arguments"`
	Task   string          `json:"task_id"`
}
type output struct {
	Text  string            `json:"text"`
	Media []json.RawMessage `json:"media"`
}
type reply struct {
	output
	OK        bool
	State     string
	Output    output
	CanCancel bool `json:"can_cancel"`
	Cancel    bool `json:"cancel_ack"`
}

func encode(v any) (string, error) { b, e := json.Marshal(v); return string(b), e }
func finished(r Record) (string, error) {
	return encode(struct {
		Job
		Text string `json:"text,omitempty"`
	}{r.Job, r.Text})
}

var unknown = errors.New("外部请求结果未确认。请在原服务核实，勿自动重提")

func (g Grant) Invoke(ctx context.Context, root, key string, raw []byte, store Ledger, validate, watch func(context.Context) error) (string, error) {
	var q request
	if _, e := strictjson.Decode(raw); e != nil || strictjson.DecodeKnownFields(raw, &q) != nil || validate(ctx) != nil {
		return "", ErrAccess
	}
	existing := q.Action == "jobs" || q.Action == "poll" || q.Action == "cancel"

	f, p, e := g.pinFor(root, existing)
	if e != nil {
		return "", ErrAccess
	}
	defer f.Close()
	if q.Action == "list" {
		return encode(g.Entries)
	}
	var record Record
	resume := q.Action == "poll" || q.Action == "cancel"
	if resume || q.Action == "jobs" {
		rows, e := g.jobs(store)
		if e != nil {
			return "", e
		}
		jobs := []Job{}
		for _, v := range rows {
			if v.State == "call" || v.State == "mcp-call" {
				continue
			}
			jobs = append(jobs, v.Job)
			if v.ID == q.Task {
				record = v
			}
		}
		if q.Action == "jobs" {
			return encode(jobs)
		}
		if record.ID == "" || q.ID != "" && q.ID != record.Entry {
			return "", ErrAccess
		}
		q.ID = record.Entry
	}
	entry, ok := g.find(q.ID)
	if !ok || !resume && q.Action != entry.Action || resume && entry.Action != "start" {
		return "", ErrAccess
	}
	tmp, e := os.MkdirTemp("", "external-call-")
	if e != nil {
		return "", ErrAccess
	}
	defer os.RemoveAll(tmp)
	args := []string{"--config", g.File, q.Action}
	ticket := filepath.Join(tmp, "task.json")
	if resume {
		if q.Action == "poll" && (record.State == "completed" || record.State == "failed") {
			if e = componentactivity.Set(g.Program.Directory, record.Binding, record.ID, false); e != nil {
				return "", e
			}
			return finished(record)
		}
		if record.State != "waiting" || len(record.Ticket) == 0 || q.Action == "cancel" && (!record.CanCancel || !entry.Cancel) {
			return "", unknown
		}
		if os.WriteFile(ticket, record.Ticket, 0600) != nil {
			return "", ErrAccess
		}
		args = append(args, ticket)
	} else {
		if key == "" || q.Task != "" {
			return "", ErrAccess
		}
		if len(q.Args) == 0 {
			q.Args = json.RawMessage("{}")
		}
		if !bytes.HasPrefix(bytes.TrimSpace(q.Args), []byte("{")) {
			return "", ErrAccess
		}
		input := filepath.Join(tmp, "arguments.json")
		if os.WriteFile(input, q.Args, 0600) != nil {
			return "", ErrAccess
		}
		if q.Action == "mcp-call" {
			args = append(args, entry.Server)
		}
		args = append(args, entry.Name, "--input", input)
		state := q.Action
		if q.Action == "start" {
			args = append(args, "--ticket", ticket)
			state = "unknown"
		}
		record = Record{Job: Job{ID: digest([]byte(key))[:24], Entry: entry.ID, Created: time.Now().UTC(), State: state}, Binding: g.binding()}
		if e = write(store, record, true); e != nil {
			return "", e
		}
	}
	guarded := func(c context.Context) error {
		if e := validate(c); e != nil {
			return e
		}
		if !existing {
			return g.Check(root)
		}
		return nil
	}
	if q.Action == "start" {
		done, e := componentactivity.Reserve(g.Program.Directory, record.Binding, record.ID, func() error { return guarded(ctx) })
		if e != nil {
			return "", e
		}
		defer done()
	}
	data, fail, guard := p.ExecutePublic(ctx, g.Program.Python, args, guarded, watch)
	var out reply
	valid := json.Unmarshal(data, &out) == nil && safeOutput(f, data)
	if q.Action == "start" {
		if saved, err := os.ReadFile(ticket); err == nil && json.Valid(saved) {
			record.Ticket = saved
			var receipt struct{ Ticket struct{ State string } }
			if json.Unmarshal(saved, &receipt) == nil && receipt.Ticket.State == "waiting" {
				record.State = "waiting"
				record.CanCancel = entry.Cancel
			}
		}
	}
	if entry.Action == "start" && q.Action != "cancel" {
		if valid && (out.OK && fail == nil || out.State == "failed") && (out.State == "completed" || out.State == "waiting" && len(record.Ticket) > 0 || out.State == "failed") {
			record.State = out.State
			record.CanCancel = out.CanCancel && entry.Cancel && out.State == "waiting"
			record.Text = out.Output.Text
		}
		if e = write(store, record, false); e != nil {
			return "", unknown
		}
		if record.State == "completed" || record.State == "failed" || record.State == "waiting" {
			if e = componentactivity.Set(g.Program.Directory, record.Binding, record.ID, record.State == "waiting"); e != nil {
				return "", e
			}
		}
	}
	if guard != nil || guarded(ctx) != nil {
		return "", ErrAccess
	}
	if q.Action == "start" {
		return finished(record)
	}
	if !valid || fail != nil || !out.OK {
		if q.Action == "poll" && record.State == "failed" {
			return finished(record)
		}
		return "", unknown
	}
	switch q.Action {
	case "poll":
		return finished(record)
	case "cancel":
		return encode(map[string]any{"task_id": record.ID, "cancel_ack": out.Cancel, "next": "poll"})
	case "mcp-call":
		out.output = out.Output
	}
	if len(out.Media) > 0 {
		return "", errors.New("服务返回了媒体。此入口只接收文本，请在原服务核对，勿重提")
	}
	return encode(map[string]any{"id": entry.ID, "text": out.Text})
}

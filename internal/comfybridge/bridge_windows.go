// Package comfybridge gives an application access to the selected local
// workflows. Only the application holds the private submission receipts.
package comfybridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"wechat-bot/internal/componentactivity"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/comfyui/workflow"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
)

const Name = "local_comfy"

var ErrAccess = errors.New("请核对本机 ComfyUI 进程、已选工作流和工具版本，重新开启授权")
var errJob = errors.New("未找到当前授权下可用的任务回执，请先用 jobs 核对任务，在原后端确认结果，勿重复提交")

// JobsTool is the restricted surface when a station owner has disabled
// media generation but still needs to check or stop a submitted task.
func JobsTool() mcptools.Tool {
	return mcptools.Tool{Name: Name, Description: "本机媒体生成已关闭。仅可查本人原任务或请求定向取消，随后再查状态。", InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["jobs","status","cancel"]},"task_id":{"type":"string"},"timeout":{"type":"string"}},"required":["action"],"additionalProperties":false}`)}
}
func JobAction(raw []byte) bool {
	var q request
	return json.Unmarshal(raw, &q) == nil && (q.Action == "jobs" || q.Action == "status" || q.Action == "cancel")
}
func Tool(export bool) mcptools.Tool {
	actions := []string{"list", "run", "jobs", "status", "cancel"}
	props := map[string]any{
		"workflow": map[string]string{"type": "string", "description": "run 的工作流 ID"},
		"inputs":   map[string]string{"type": "object", "description": "run 的参数，按 list 返回的标识填写"},
		"task_id":  map[string]string{"type": "string", "description": "status、cancel 或 export 的本应用任务编号"},
		"timeout":  map[string]string{"type": "string", "description": "单次操作超时，如 30s 或 2m，受当前对话时限约束"},
	}
	if export {
		actions = append(actions, "export")
		props["path"] = map[string]string{"type": "string", "description": "项目内新文件的相对路径，图片 .png 或视频 .mp4"}
		props["index"] = map[string]any{"type": "integer", "minimum": 0, "description": "从 0 开始的图片序号，视频只用 0"}
	}
	props["action"] = map[string]any{"type": "string", "enum": actions}
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": []string{"action"}, "additionalProperties": false})
	return mcptools.Tool{Name: Name, Description: "本机 ComfyUI。先 list 查看已授权工作流与参数，run 提交一次。jobs 恢复本人任务，status 查进度，cancel 定向请求取消后另查状态。仅在授权新建时可 export。", InputSchema: schema}
}

type Grant struct {
	Music     bool                    `json:"music,omitempty"`
	Tool      portablebridge.Approval `json:"tool"`
	Backend   comfyui.Listener        `json:"backend"`
	Directory string                  `json:"directory"`
	Workflows []workflow.View         `json:"workflows"`
}

func discover(root string) (portablebridge.Approval, portablebridge.Package) {
	c, err := pluginhost.DiscoverTools(root)
	if err != nil {
		return portablebridge.Approval{}, portablebridge.Package{}
	}
	return portablebridge.DiscoverNative(root, "comfyui", ">=0.1.5 <0.2.0", c)
}
func (g Grant) lookup(root string, existing bool) (portablebridge.Approval, portablebridge.Package) {
	if !existing {
		if g.Music {
			return discoverMusic(root)
		}
		return discover(root)
	}
	c, e := pluginhost.DiscoverTools(root)
	if e != nil {
		return portablebridge.Approval{}, portablebridge.Package{}
	}
	if g.Music {
		return portablebridge.DiscoverWithFiles(root, "yue", ">=0.1.4 <0.2.0", c.ForExistingJobs("yue"), originalFile, coverFile)
	}
	return portablebridge.DiscoverNative(root, "comfyui", ">=0.1.5 <0.2.0", c.ForExistingJobs("comfyui"))
}
func (g Grant) Matches(root string, existing bool) bool {
	current, _ := g.lookup(root, existing)
	return current.Descriptor != "" && current == g.Tool
}
func (g Grant) SessionTool(root string, read, export bool) mcptools.Tool {
	if !g.Matches(root, false) {
		return JobsTool()
	}
	return g.ModelTool(read, export)
}
func (g Grant) args(args []string) []string {
	if g.Directory != "" {
		return append(args, "--workflows", g.Directory)
	}
	return args
}
func Inspect(ctx context.Context, root, dir string, port uint16) (Grant, error) {
	var g Grant
	if dir != "" && (!filepath.IsAbs(dir) || strings.HasPrefix(dir, "\\") || strings.HasPrefix(dir, "/")) {
		return g, errors.New("请填写本机工作流目录的绝对路径，或留空使用内置模板")
	}
	g.Directory = dir
	a, p := discover(root)
	if a.Descriptor == "" {
		return g, errors.New("请在 publictools 安装并启用一份 ComfyUI 工具 0.1.5 或兼容版本")
	}
	g.Tool = a
	l, e := comfyui.LocalListener(port)
	if e != nil {
		return g, errors.New("请先启动可信的 ComfyUI，确认仅监听 127.0.0.1 并核对端口")
	}
	g.Backend = l
	check := func(c context.Context) error {
		if c.Err() != nil {
			return c.Err()
		}
		return l.Verify()
	}
	data, fail, e := p.ExecutePublic(ctx, "", g.args([]string{"list"}), check, check)
	var result struct {
		OK        bool
		Workflows []workflow.View
	}
	if fail != nil || e != nil || json.Unmarshal(data, &result) != nil || !result.OK || len(result.Workflows) == 0 {
		return g, errors.New("无法读取工作流，请检查工具文件、registry.json 和工作流图")
	}
	g.Workflows = result.Workflows
	return g, nil
}

// Compare the exact inspection, including the owner process creation time.
// Never accept a caller-supplied path, graph or view as approval evidence.
func (g Grant) Stamp() string { b, _ := json.Marshal(g); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (g Grant) Select(stamp string, ids []string) (Grant, error) {
	if stamp != g.Stamp() || len(ids) == 0 {
		return Grant{}, ErrAccess
	}
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	var views []workflow.View
	for _, v := range g.Workflows {
		if selected[v.ID] {
			views = append(views, v)
		}
	}
	if len(views) != len(ids) {
		return Grant{}, ErrAccess
	}
	g.Workflows = views
	return g, nil
}

type Job struct {
	ID       string    `json:"task_id"`
	Workflow string    `json:"workflow"`
	Kind     string    `json:"output_kind"`
	State    string    `json:"state"`
	Started  time.Time `json:"started"`
}
type Record struct {
	Job
	Backend     comfyui.Listener
	Fingerprint string
	Ticket      json.RawMessage
}

// A nil record reads the ledger. Create must reject an existing ID, even
// when a previous invocation ended without a recoverable ticket.
type Ledger func(record *Record, create bool) ([]Record, error)

func (g Grant) owns(r Record) bool {
	for _, v := range g.Workflows {
		if (r.Kind == "audio") == g.Music && r.Backend == g.Backend && v.ID == r.Workflow && v.Fingerprint == r.Fingerprint {
			return true
		}
	}
	return false
}
func (g Grant) Jobs(store Ledger) ([]Job, error) {
	release, err := componentactivity.Lock(g.Tool.Directory)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, e := store(nil, false)
	if e != nil {
		return nil, e
	}
	jobs := []Job{}
	for i := len(rows) - 1; i >= 0; i-- {
		if g.owns(rows[i]) {
			v := rows[i]
			if len(v.Ticket) > 0 && string(v.Ticket) != "null" {
				switch v.State {
				case "completed", "failed", "cancelled", "not_accepted", "not_started":
				default:
					if err := componentactivity.RestorePending(g.Tool.Directory, v.Fingerprint, v.ID); err != nil {
						return nil, err
					}
				}
			}
			jobs = append(jobs, rows[i].Job)
		}
	}
	return jobs, e
}
func encode(v any) (string, error) { b, e := json.Marshal(v); return string(b), e }

type request struct {
	Reference                       string
	Resource                        string `json:"resource_version"`
	Action, Workflow, Path, Timeout string
	Inputs                          map[string]json.RawMessage
	ID                              string `json:"task_id"`
	Index                           int
}
type result struct {
	Effective json.RawMessage
	OK        bool
	State     string
	Count     int
	Cancel    bool `json:"cancel_dispatched"`
	Bytes     int64
	SHA256    string
}

func (g Grant) Invoke(ctx context.Context, root, key string, raw []byte, store Ledger, validate, watch func(context.Context) error, save portablebridge.Save) (string, error) {
	return g.InvokeWithInput(ctx, root, key, raw, store, validate, watch, save, nil)
}
func (g Grant) InvokeWithInput(ctx context.Context, root, key string, raw []byte, store Ledger, validate, watch func(context.Context) error, save portablebridge.Save, in *portablebridge.Input) (string, error) {
	var q request
	if json.Unmarshal(raw, &q) != nil || validate(ctx) != nil || g.Backend.Verify() != nil {
		return "", ErrAccess
	}
	existing := JobAction(raw)
	current, pkg := g.lookup(root, existing)
	if current.Descriptor == "" || current != g.Tool {
		return "", ErrAccess
	}
	original := validate
	validate = func(c context.Context) error {
		if err := original(c); err != nil {
			return err
		}
		if !g.Matches(root, existing) {
			return ErrAccess
		}
		return nil
	}
	switch q.Action {
	case "list":
		if g.Music {
			return encode(map[string]any{"workflows": g.Workflows, "reference_read": in != nil, "export": save != nil})
		}
		return encode(map[string]any{"workflows": g.Workflows, "export": save != nil})
	case "jobs":
		jobs, e := g.Jobs(store)
		if e != nil {
			return "", e
		}
		return encode(jobs)
	case "plan":
		if !g.Music {
			return "", ErrAccess
		}
	case "run", "status", "cancel", "export":
	default:
		return "", ErrAccess
	}
	if q.Timeout == "" {
		q.Timeout = "2m"
	}
	if d, e := time.ParseDuration(q.Timeout); e != nil || d <= 0 {
		return "", errors.New("请填写正数超时时间，如 30s")
	}
	tmp, e := os.MkdirTemp("", "comfy-task-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(tmp)
	ticket := filepath.Join(tmp, "ticket.json")
	args := []string{q.Action, "--ticket", ticket, "--timeout", q.Timeout}
	var job Record
	var dest string
	if q.Action == "run" || q.Action == "plan" {
		for _, v := range g.Workflows {
			if v.ID == q.Workflow {
				job = Record{Backend: g.Backend, Fingerprint: v.Fingerprint, Job: Job{Workflow: v.ID, Kind: v.OutputKind, Started: time.Now().UTC(), State: "unknown", ID: fmt.Sprintf("%x", sha256.Sum256([]byte(key)))[:24]}}
			}
		}
		if job.Fingerprint == "" || key == "" {
			return "", ErrAccess
		}
		if q.Inputs == nil {
			q.Inputs = map[string]json.RawMessage{}
		}
		inputs := filepath.Join(tmp, "inputs.json")
		if g.Music {
			args, e = musicArgs(ctx, q, in, tmp, inputs, ticket, g.Backend)
			if e != nil {
				return "", e
			}
		}
		b, _ := json.Marshal(q.Inputs)
		if e = os.WriteFile(inputs, b, 0600); e != nil {
			return "", e
		}
		if !g.Music {
			args = g.args(append(args, "--workflow", job.Workflow, "--inputs", inputs, "--port", strconv.Itoa(int(g.Backend.Port)), "--expected-backend", fmt.Sprintf("%d:%d", g.Backend.PID, g.Backend.Created), "--expected-fingerprint", job.Fingerprint))
		}
		if q.Action == "run" {
			if _, e = store(&job, true); e != nil {
				return "", e
			}
		}
	} else {
		rows, e := store(nil, false)
		if e != nil {
			return "", e
		}
		for _, r := range rows {
			if r.ID == q.ID && g.owns(r) {
				job = r
				break
			}
		}
		if len(job.Ticket) == 0 || job.State == "not_accepted" {
			return "", errJob
		}
		if e = os.WriteFile(ticket, job.Ticket, 0600); e != nil {
			return "", e
		}
		if q.Action == "export" {
			ext := ".png"
			if g.Music {
				ext = ".flac"
			} else if job.Kind == "video" {
				ext = ".mp4"
			}
			if save == nil || !fs.ValidPath(q.Path) || !filepath.IsLocal(q.Path) || strings.ContainsAny(q.Path, "\\:") || !strings.EqualFold(filepath.Ext(q.Path), ext) || q.Index < 0 || (g.Music || job.Kind == "video") && q.Index != 0 {
				return "", errors.New("请授权项目新建文件并核对成品路径、扩展名和序号")
			}
			dest = filepath.Join(tmp, "product"+ext)
			args = append(args, "--output", dest)
			if g.Music {
				args, e = musicExport(args)
				if e != nil {
					return "", e
				}
			} else {
				args = append(args, "--index", strconv.Itoa(q.Index))
			}
		}
	}
	binding := job.Fingerprint
	if q.Action == "run" {
		done, e := componentactivity.Reserve(g.Tool.Directory, binding, job.ID, func() error { return validate(ctx) })
		if e != nil {
			return "", e
		}
		defer done()
	}
	data, fail, guard := pkg.ExecuteNative(ctx, tmp, args, validate, watch)
	var out result
	ok := json.Unmarshal(data, &out) == nil && out.OK && fail == nil && guard == nil
	if q.Action == "plan" {
		if guard != nil {
			return "", guard
		}
		if !ok || out.State != "planned" {
			return "", errors.New("YuE 预检未通过，未提交。请核对 YuE2 节点、时长、采样参数和 PCM16 参考录音")
		}
		return encode(map[string]any{"state": out.State, "effective": out.Effective})
	}
	if q.Action == "run" {
		// Tool.exe publishes before submitting. Preserve that receipt even on
		// cancellation, lost stdout or a revoked session, under the original owner.
		b, err := os.ReadFile(ticket)
		if err == nil && json.Valid(b) {
			job.Ticket = b
			if ok && out.State == "submitted" || out.State == "not_accepted" {
				job.State = out.State
			}
		} else if os.IsNotExist(err) {
			job.State = "not_started"
		}
		if _, e = store(&job, false); e != nil {
			return "", errors.New("保存回执失败，请在本机后端核对任务，勿重复提交")
		}
		if job.State == "not_started" || job.State == "not_accepted" {
			if e = componentactivity.Set(g.Tool.Directory, binding, job.ID, false); e != nil {
				return "", e
			}
		}
		if guard != nil {
			return "", guard
		}
		if job.State == "not_started" {
			return "", errors.New("未提交，请检查参数、工作流指纹、后端版本与端口")
		}
		if g.Music && ok {
			return encode(struct {
				Job
				Effective json.RawMessage `json:"effective"`
			}{job.Job, out.Effective})
		}
		return encode(job.Job)
	}
	if guard != nil {
		return "", guard
	}
	if !ok {
		return "", errors.New("操作未确认，请查询原任务状态并核对本机后端及成品序号")
	}
	switch q.Action {
	case "export":
		return save.Verified(dest, q.Path, out.Bytes, out.SHA256)
	case "cancel":
		return encode(map[string]any{"task_id": job.ID, "cancel_dispatched": out.Cancel, "next": "status"})
	default:
		job.State = out.State
		if _, e = store(&job, false); e != nil {
			return "", e
		}
		if out.State == "completed" || out.State == "failed" || out.State == "cancelled" {
			if e = componentactivity.Set(g.Tool.Directory, binding, job.ID, false); e != nil {
				return "", e
			}
		}
		return encode(map[string]any{"task_id": job.ID, "state": out.State, "count": out.Count})
	}
}

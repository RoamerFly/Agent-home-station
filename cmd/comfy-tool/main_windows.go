// Tool.exe is the local owner's entrypoint. Hosted agents retain the station's
// grant checks. This executable never starts a backend or reads station data.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/comfyui/workflow"
	starters "wechat-bot/internal/station/comfy_starters"
)

type result = map[string]any

type receipt struct {
	Key         string           `json:"key"`
	Ref         comfyui.JobRef   `json:"job"`
	Backend     comfyui.Listener `json:"backend"`
	Workflow    string           `json:"workflow_id"`
	Fingerprint string           `json:"fingerprint"`
	Graph       string           `json:"graph_sha256"`
	Kind        string           `json:"output_kind"`
}

type options struct {
	action, root, id, inputs, ticket, out string
	port, index                           int
	timeout                               time.Duration
}

func parse(args []string) (options, error) {
	var p options
	if len(args) == 0 {
		return p, errors.New("请选择 list、run、status、cancel 或 export")
	}
	p.action = args[0]
	flags := flag.NewFlagSet(p.action, flag.ContinueOnError)
	if p.action == "list" || p.action == "run" {
		flags.StringVar(&p.root, "workflows", "", "已批准的工作流目录，留空使用内置模板")
	}
	if p.action == "run" {
		flags.IntVar(&p.port, "port", 8188, "本机 ComfyUI 端口")
		flags.StringVar(&p.id, "workflow", "", "工作流 ID")
		flags.StringVar(&p.inputs, "inputs", "", "JSON 参数文件")
	}
	if p.action == "export" {
		flags.StringVar(&p.out, "output", "", "新建 PNG 或 MP4 文件")
		flags.IntVar(&p.index, "index", 0, "从 0 开始的图片编号")
	}
	switch p.action {
	case "list":
	case "run", "status", "cancel", "export":
		flags.StringVar(&p.ticket, "ticket", "", "任务文件，提交时新建，后续查询时沿用")
		flags.DurationVar(&p.timeout, "timeout", 2*time.Minute, "单次操作超时，如 30s、5m")
	default:
		return p, errors.New("请选择 list、run、status、cancel 或 export")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return p, err
	}
	if flags.NArg() != 0 || (p.action != "list" && (p.ticket == "" || p.timeout <= 0)) || (p.action == "run" && (p.port < 1 || p.port > 65535 || p.id == "")) || (p.action == "export" && (p.out == "" || p.index < 0)) {
		return p, errors.New("参数无效或缺少必需项，请查看 README.md")
	}
	return p, nil
}

func loadJSON(path string, target any) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	raw, err := workflow.ReadRegular(path, workflow.MaxJSON)
	if err != nil {
		return err
	}
	return workflow.StrictDecode([]byte(strings.TrimPrefix(string(raw), "\ufeff")), target)
}

func catalog(dir string) ([]workflow.Workflow, error) {
	if dir == "" {
		return workflow.LoadEmbedded(starters.Files)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return workflow.Load(dir)
}

// Publish without replacement. Callers must never partially overwrite a
// receipt or output, including when two submissions use the same ticket.
func publish(path string, data []byte) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".comfy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	src, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFile(src, dest)
}

func submit(ctx context.Context, p options, w workflow.Workflow) (result, error) {
	inputs := map[string]json.RawMessage{}
	if p.inputs != "" {
		if err := loadJSON(p.inputs, &inputs); err != nil || inputs == nil {
			return nil, errors.New("参数文件必须是 JSON 对象")
		}
	}
	for _, v := range inputs {
		var text string
		if json.Unmarshal(v, &text) == nil && strings.Contains(strings.ToLower(text), "wxref-") {
			return nil, errors.New("微信私有素材请在原工作台中使用")
		}
	}
	graph, sha, err := w.Prepare(inputs)
	if err != nil {
		return nil, err
	}
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	t := receipt{Key: hex.EncodeToString(nonce[:]), Workflow: w.ID, Fingerprint: w.Fingerprint, Graph: sha, Kind: w.OutputKind}
	t.Ref, err = comfyui.NewJobRef(t.Key, w.SaveNode)
	if err != nil {
		return nil, err
	}
	prepare := comfyui.Prepare
	if w.OutputKind == "video" {
		prepare = comfyui.PrepareMP4
	}
	prepared, err := prepare(graph, sha, t.Ref)
	if err != nil {
		return nil, err
	}
	t.Backend, err = comfyui.LocalListener(uint16(p.port))
	if err != nil {
		return nil, errors.New("未找到只监听本机 127.0.0.1 的 ComfyUI，请检查端口")
	}
	c, err := comfyui.NewOwnedClient(t.Backend.Port, t.Backend.Verify)
	if err != nil {
		return nil, err
	}
	defer c.CloseIdleConnections()
	defer comfyui.StopTracking(t.Ref)
	if err = c.CheckVersion(ctx, w.Version); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if err = publish(p.ticket, raw); err != nil {
		return nil, fmt.Errorf("无法新建任务文件，未提交。若文件已存在，请查询原任务。%w", err)
	}
	out := result{"job_id": t.Ref.ID, "workflow_id": w.ID, "output_kind": w.OutputKind, "ticket": p.ticket}
	if err = c.Submit(ctx, prepared); err != nil {
		if errors.Is(err, comfyui.ErrSubmissionUnknown) {
			out["state"] = "unknown"
			out["next"] = "请用原任务文件查询，勿重复提交"
		} else {
			out["state"] = "not_accepted"
		}
		return out, err
	}
	out["state"] = "submitted"
	return out, nil
}

func resume(ctx context.Context, p options) (result, error) {
	var t receipt
	if err := loadJSON(p.ticket, &t); err != nil {
		return nil, errors.New("任务文件无效")
	}
	ref, err := comfyui.NewJobRef(t.Key, t.Ref.SaveNode)
	if err != nil || ref != t.Ref || (t.Kind != "image" && t.Kind != "video") {
		return nil, errors.New("任务标识不匹配")
	}
	c, err := comfyui.NewOwnedClient(t.Backend.Port, t.Backend.Verify)
	if err != nil {
		return nil, errors.New("原 ComfyUI 实例已关闭或端口归属已改变，请在原后端核对历史")
	}
	defer c.CloseIdleConnections()
	out := result{"job_id": ref.ID, "workflow_id": t.Workflow, "output_kind": t.Kind}
	if p.action == "cancel" {
		sent, err := c.Cancel(ctx, ref)
		if err != nil {
			return out, err
		}
		out["cancel_dispatched"] = sent
		out["next"] = "请再查询任务状态"
		return out, nil
	}
	if p.action == "status" {
		if t.Kind == "video" {
			status, err := c.VideoStatus(ctx, ref)
			if err != nil {
				return out, err
			}
			out["state"], out["count"] = status.State, status.VideoCount
		} else {
			status, err := c.Status(ctx, ref)
			if err != nil {
				return out, err
			}
			out["state"], out["count"] = status.State, status.ImageCount
		}
		return out, nil
	}
	var data []byte
	if t.Kind == "video" {
		if p.index != 0 || !strings.EqualFold(filepath.Ext(p.out), ".mp4") {
			return nil, errors.New("视频必须导出到新的 MP4 文件，编号为 0")
		}
		video, err := c.FetchMP4(ctx, ref)
		if err != nil {
			return out, err
		}
		data = video.Data
	} else {
		if !strings.EqualFold(filepath.Ext(p.out), ".png") {
			return nil, errors.New("图片必须导出到新的 PNG 文件")
		}
		image, err := c.FetchPNG(ctx, ref, p.index)
		if err != nil {
			return out, err
		}
		data = image.Data
		out["width"], out["height"] = image.Width, image.Height
	}
	if err := publish(p.out, data); err != nil {
		return out, err
	}
	out["file"], out["bytes"], out["sha256"], out["index"] = p.out, len(data), workflow.Digest(data), p.index
	return out, nil
}

func execute(p options) (result, error) {
	if p.action == "list" || p.action == "run" {
		items, err := catalog(p.root)
		if err != nil {
			return nil, err
		}
		if p.action == "list" {
			return result{"workflows": workflow.Views(items)}, nil
		}
		for _, w := range items {
			if w.ID == p.id {
				ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
				defer cancel()
				return submit(ctx, p, w)
			}
		}
		return nil, errors.New("此目录中没有登记该工作流")
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	return resume(ctx, p)
}

func prompt(reader *bufio.Reader) ([]string, error) {
	ask := func(label string) string {
		fmt.Print(label + " ")
		text, _ := reader.ReadString('\n')
		return strings.Trim(strings.TrimSpace(text), "\"")
	}
	action := map[string]string{"1": "list", "2": "run", "3": "status", "4": "cancel", "5": "export"}[ask("1 查看工作流  2 提交  3 查询  4 取消  5 导出\n请选择")]
	if action == "" {
		return nil, errors.New("请输入 1 至 5")
	}
	args := []string{action}
	if action == "list" || action == "run" {
		root := ask("工作流目录（回车使用内置模板）")
		if root != "" {
			args = append(args, "--workflows", root)
		}
		if action == "run" {
			items, err := catalog(root)
			if err != nil {
				return nil, err
			}
			for _, w := range items {
				fmt.Println(w.ID, w.Label)
			}
			args = append(args, "--workflow", ask("工作流 ID"), "--inputs", ask("参数 JSON 文件（无参数请回车）"))
			if port := ask("本机端口（默认 8188）"); port != "" {
				args = append(args, "--port", port)
			}
		}
	}
	if action != "list" {
		args = append(args, "--ticket", ask("任务文件路径（提交时填写新文件名）"))
	}
	if action == "export" {
		args = append(args, "--output", ask("导出到新的 PNG 或 MP4 路径"))
	}
	return args, nil
}

func main() {
	argv := os.Args[1:]
	interactive := len(argv) == 0
	var err error
	reader := bufio.NewReader(os.Stdin)
	if interactive {
		argv, err = prompt(reader)
	}
	var out result
	if err == nil {
		var p options
		p, err = parse(argv)
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		if err == nil {
			out, err = execute(p)
		}
	}
	if out == nil {
		out = result{}
	}
	out["ok"] = err == nil
	if err != nil {
		out["error"] = err.Error()
	}
	enc := json.NewEncoder(os.Stdout)
	if interactive {
		enc.SetIndent("", "  ")
	}
	if enc.Encode(out) != nil {
		os.Exit(1)
	}
	if interactive {
		fmt.Print("按回车关闭。")
		_, _ = io.CopyN(io.Discard, reader, 1)
	}
	if err != nil {
		os.Exit(1)
	}
}

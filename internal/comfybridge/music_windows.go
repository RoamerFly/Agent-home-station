package comfybridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/comfyui/workflow"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
)

const originalFile = "workflows/audio_yue2_text_to_music.json"
const coverFile = "workflows/audio_yue2_music_cover.json"

func discoverMusic(root string) (portablebridge.Approval, portablebridge.Package) {
	c, e := pluginhost.DiscoverTools(root)
	if e != nil {
		return portablebridge.Approval{}, portablebridge.Package{}
	}
	return portablebridge.DiscoverWithFiles(root, "yue", ">=0.1.4 <0.2.0", c, originalFile, coverFile)
}

func InspectFor(ctx context.Context, root, dir string, port uint16, music bool) (Grant, error) {
	if !music {
		return Inspect(ctx, root, dir, port)
	}
	if ctx.Err() != nil || dir != "" {
		return Grant{}, ErrAccess
	}
	a, p := discoverMusic(root)
	if a.Descriptor == "" {
		return Grant{}, errors.New("请在 publictools 安装并启用 YuE 作曲 0.1.4 或兼容版本")
	}
	backend, e := comfyui.LocalListener(port)
	if e != nil {
		return Grant{}, errors.New("请核对本机 YuE2 服务和端口，服务应只监听 127.0.0.1")
	}
	params := []workflow.ParameterView{
		{ID: "style", Label: "风格", Kind: "string", Required: true}, {ID: "lyrics", Label: "歌词", Kind: "string", Required: true},
		{ID: "duration_seconds", Label: "时长（秒）", Kind: "number", Required: true}, {ID: "min_duration_seconds", Label: "最短时长", Kind: "number"},
		{ID: "seed", Label: "种子", Kind: "integer"}, {ID: "vocal_gender", Label: "声别提示", Kind: "string", Choices: []string{"female", "male"}},
		{ID: "text_guidance_scale", Label: "文本引导强度", Kind: "number"}, {ID: "sampling", Label: "分阶段采样参数", Kind: "object"},
	}
	return Grant{Music: true, Tool: a, Backend: backend, Workflows: []workflow.View{
		{ID: "original", Label: "YuE 原创", Version: "YuE2", Fingerprint: p.Files[originalFile], OutputKind: "audio", Parameters: append(params, workflow.ParameterView{ID: "planning_mode", Label: "规划模式", Kind: "string", Choices: []string{"off", "melody", "full"}})},
		{ID: "cover", Label: "YuE 翻唱", Version: "YuE2", Fingerprint: p.Files[coverFile], OutputKind: "audio", Parameters: append(params, workflow.ParameterView{ID: "reference_mode", Label: "参考模式", Kind: "string", Choices: []string{"melody", "full"}})},
	}}, nil
}

func (g Grant) ModelTool(read, export bool) mcptools.Tool {
	if !g.Music {
		return Tool(export)
	}
	actions := []string{"list", "jobs", "status", "cancel"}
	modes := []string{}
	props := map[string]any{"task_id": map[string]string{"type": "string"}, "timeout": map[string]string{"type": "string", "description": "单次操作时限，如 2m"}}
	for _, v := range g.Workflows {
		if v.ID == "cover" {
			if !read {
				continue
			}
			props["reference"] = map[string]string{"type": "string", "description": "翻唱必填，已授权项目内的 PCM16 WAV 相对路径，最大 64 MiB"}
			props["resource_version"] = map[string]string{"type": "string", "description": "可选的参考文件版本"}
		}
		modes = append(modes, v.ID)
	}
	if len(modes) > 0 {
		actions = append(actions, "plan", "run")
		props["workflow"] = map[string]any{"type": "string", "enum": modes}
		props["inputs"] = map[string]string{"type": "object", "description": "style、lyrics、duration_seconds 和 list 给出的可选参数。采样用 sampling 对象，如 render 下的 steps。"}
	}
	if export {
		actions = append(actions, "export")
		props["path"] = map[string]string{"type": "string", "description": "项目内新文件的相对路径，扩展名 .flac"}
	}
	props["action"] = map[string]any{"type": "string", "enum": actions}
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": []string{"action"}, "additionalProperties": false})
	return mcptools.Tool{Name: Name, InputSchema: schema, Description: "本机 YuE 作曲。先 list 查看授权，plan 预检 workflow 与 inputs，仅按用户明确要求 run 一次。翻唱仅用本人指定且有权处理的项目录音，提交会复制到本机后端。jobs 查看任务，按 task_id 用 status 核对或 cancel 请求取消，勿自动重提。export 仅保存 FLAC，不发送。"}
}

func musicArgs(ctx context.Context, q request, in *portablebridge.Input, tmp, inputs, ticket string, backend comfyui.Listener) ([]string, error) {
	args := []string{q.Action, "--inputs", inputs, "--timeout", q.Timeout, "--port", strconv.Itoa(int(backend.Port)), "--expected-backend", fmt.Sprintf("%d:%d", backend.PID, backend.Created)}
	if q.Action == "run" {
		args = append(args, "--ticket", ticket)
	}
	for k := range q.Inputs {
		if strings.EqualFold(k, "mode") {
			return nil, errors.New("请用 workflow 指定 original 或 cover，无需在 inputs 传入 mode")
		}
	}
	q.Inputs["mode"], _ = json.Marshal(q.Workflow)
	if q.Workflow == "original" && q.Reference == "" {
		return args, nil
	}
	if q.Workflow != "cover" || in == nil || !strings.EqualFold(filepath.Ext(q.Reference), ".wav") {
		return nil, errors.New("翻唱需要授权项目读取并指定 reference 参考 WAV，原创不使用参考音频")
	}
	f, _, e := in.Access.OpenRead(ctx, in.Version, in.Root, q.Reference, q.Resource)
	if e != nil {
		return nil, portablebridge.ErrAccess
	}
	defer f.Close()
	if f.Size > 64<<20 {
		return nil, errors.New("YuE 翻唱参考录音最多 64 MiB，请先裁剪")
	}
	path := filepath.Join(tmp, "reference.wav")
	out, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, portablebridge.ErrAccess
	}
	n, e := io.Copy(out, f)
	if closeErr := out.Close(); e != nil || closeErr != nil || n != f.Size {
		return nil, portablebridge.ErrAccess
	}
	return append(args, "--reference", path), nil
}

func musicExport(args []string) ([]string, error) {
	path, e := exec.LookPath("ffmpeg.exe")
	if e != nil || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return nil, errors.New("请将可信本机 FFmpeg 加入 Windows PATH，重启应用后再导出原任务")
	}
	return append(args, "--ffmpeg", path), nil
}

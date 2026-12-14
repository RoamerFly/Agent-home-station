// Owner CLI for the existing YuE2 compiler and local ComfyUI audio protocol.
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
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/comfyui/ownerio"
	"wechat-bot/internal/comfyui/workflow"
	"wechat-bot/internal/mediadecode"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/stationyue"
)

type result = map[string]any
type receipt struct {
	Key       string               `json:"key"`
	Ref       comfyui.JobRef       `json:"job"`
	Backend   comfyui.Listener     `json:"backend"`
	Template  string               `json:"template_sha256"`
	Graph     string               `json:"graph_sha256"`
	Effective stationyue.Effective `json:"effective"`
}
type inputs struct {
	Mode          stationyue.Mode           `json:"mode"`
	Style         string                    `json:"style"`
	Lyrics        string                    `json:"lyrics"`
	Duration      float64                   `json:"duration_seconds"`
	Minimum       *float64                  `json:"min_duration_seconds,omitempty"`
	Guidance      *float64                  `json:"text_guidance_scale,omitempty"`
	Gender        string                    `json:"vocal_gender,omitempty"`
	Seed          int64                     `json:"seed"`
	Plan          string                    `json:"planning_mode,omitempty"`
	ReferenceMode string                    `json:"reference_mode,omitempty"`
	Sampling      map[string]map[string]any `json:"sampling,omitempty"`
}
type options struct {
	action, inputs, ticket, reference, output, ffmpeg, backend string
	port                                                       int
	timeout                                                    time.Duration
}

var pins = map[stationyue.Mode]string{
	stationyue.ModeOriginal: "7913a9f17e41ce21b11effcc173752231965fad20d7380ac0f302b3ff06993e8",
	stationyue.ModeCover:    "929d239ba3577991b47e1dbd4280433a9f626dd9ac5c75e9524eff48e5b82e54",
}

func parse(args []string) (options, error) {
	var p options
	f := flag.NewFlagSet("Tool.exe", flag.ContinueOnError)
	f.Usage = func() { fmt.Fprintln(os.Stderr, "Tool.exe plan|run|status|cancel|export [参数]"); f.PrintDefaults() }
	if len(args) == 0 {
		return p, flag.ErrHelp
	}
	p.action = args[0]
	f.DurationVar(&p.timeout, "timeout", 2*time.Minute, "本次请求时限，0 表示不额外限时")
	if p.action != "plan" {
		f.StringVar(&p.ticket, "ticket", "", "任务文件 JSON")
	}
	switch p.action {
	case "plan", "run":
		f.StringVar(&p.inputs, "inputs", "", "作曲参数 JSON")
		f.StringVar(&p.backend, "expected-backend", "", "已核对的进程编号和创建时间")
		f.IntVar(&p.port, "port", 8188, "本机 YuE2 端口")
		f.StringVar(&p.reference, "reference", "", "翻唱参考 WAV")
	case "status", "cancel":
	case "export":
		f.StringVar(&p.output, "output", "", "新的 FLAC 路径")
		f.StringVar(&p.ffmpeg, "ffmpeg", "", "本机 FFmpeg 路径")
	case "help", "-h", "--help":
		f.Usage()
		return p, flag.ErrHelp
	default:
		f.Usage()
		return p, errors.New("未知操作")
	}
	if err := f.Parse(args[1:]); err != nil {
		return p, err
	}
	if f.NArg() != 0 || p.timeout < 0 || p.action != "plan" && p.ticket == "" {
		return p, errors.New("请检查参数及 --ticket 任务文件")
	}
	if (p.action == "run" || p.action == "plan") && (p.port < 1 || p.port > 65535 || p.inputs == "") {
		return p, errors.New("请指定作曲参数和正确端口")
	}
	if p.action == "export" && (p.ffmpeg == "" || !strings.EqualFold(filepath.Ext(p.output), ".flac")) {
		return p, errors.New("请指定 --ffmpeg 和 --output 新 FLAC 文件")
	}
	return p, nil
}
func prepare(p options, ref comfyui.JobRef) (stationyue.Request, []byte, error) {
	var i inputs
	var r stationyue.Request
	if err := ownerio.LoadJSON(p.inputs, &i); err != nil {
		return r, nil, fmt.Errorf("无法读取作曲参数 %w", err)
	}
	r = stationyue.Request{Mode: i.Mode, Style: i.Style, Lyrics: i.Lyrics, DurationSeconds: i.Duration, MinDurationSeconds: i.Minimum, TextGuidanceScale: i.Guidance, VocalGender: i.Gender, Seed: i.Seed, PlanningMode: i.Plan, ReferenceMode: i.ReferenceMode, Sampling: i.Sampling}
	if r.Mode == stationyue.ModeOriginal {
		if p.reference != "" || r.ReferenceMode != "" {
			return r, nil, errors.New("原创模式不能带参考音频或参考模式")
		}
		return r, nil, nil
	}
	if r.Mode != stationyue.ModeCover || p.reference == "" {
		return r, nil, errors.New("请选择 original 或 cover，翻唱须指定 --reference")
	}
	path, err := filepath.Abs(p.reference)
	if err != nil {
		return r, nil, err
	}
	wav, err := workflow.ReadRegular(path, 64<<20)
	if err != nil {
		return r, nil, errors.New("请指定不超过 64 MiB 的参考 WAV")
	}
	if _, _, err = mediaspec.PCM16WAVInfo(wav); err != nil {
		return r, nil, errors.New("参考音频须为 PCM16 WAV")
	}
	r.ReferenceBasename, err = comfyui.ReferenceWAVName(ref)
	r.ReferenceSHA256 = workflow.Digest(wav)
	return r, wav, err
}

func submit(ctx context.Context, p options) (result, error) {
	var nonce [32]byte
	rand.Read(nonce[:])
	t := receipt{Key: hex.EncodeToString(nonce[:])}
	var err error
	t.Ref, err = comfyui.NewJobRef(t.Key, "10")
	if err != nil {
		return nil, err
	}
	defer comfyui.StopTracking(t.Ref)
	r, wav, err := prepare(p, t.Ref)
	if err != nil {
		return nil, err
	}
	t.Backend, err = comfyui.LocalListener(uint16(p.port))
	if err != nil {
		return nil, errors.New("请检查 127.0.0.1 上的 YuE2 服务及端口")
	}
	if p.backend != "" && p.backend != fmt.Sprintf("%d:%d", t.Backend.PID, t.Backend.Created) {
		return nil, errors.New("已核对的 YuE2 进程已变化")
	}
	c, err := comfyui.NewOwnedClient(t.Backend.Port, t.Backend.Verify)
	if err != nil {
		return nil, err
	}
	defer c.CloseIdleConnections()
	if err = c.Check(ctx); err != nil {
		return nil, err
	}
	specs, err := c.YuERequiredNodeSchemas(ctx)
	if err != nil {
		return nil, errors.New("请检查 YuE2 作曲节点和采样器")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	compiler := stationyue.Compiler{WorkflowDir: filepath.Join(filepath.Dir(exe), "workflows"), PinnedTemplateSHA256: pins, ObjectInfo: specs}
	recipe, err := compiler.Compile(r)
	if err != nil {
		return nil, err
	}
	job, err := comfyui.PrepareFLAC(recipe.Graph, recipe.EffectiveSHA256, t.Ref)
	if err != nil {
		return nil, err
	}
	t.Template, t.Graph, t.Effective = recipe.SourceSHA256, recipe.EffectiveSHA256, recipe.Effective
	out := result{"effective": t.Effective, "template_sha256": t.Template, "graph_sha256": t.Graph, "state": "planned"}
	if p.action == "plan" {
		return out, nil
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if err = ownerio.Publish(p.ticket, raw); err != nil {
		return nil, fmt.Errorf("无法新建任务文件，未提交。已有任务请使用 status 查询。%w", err)
	}
	out["job_id"] = t.Ref.ID
	out["ticket"] = p.ticket
	out["state"] = "not_accepted"
	if len(wav) > 0 {
		name, e := c.UploadWAV(ctx, t.Ref, wav)
		if e != nil || name != r.ReferenceBasename {
			return out, errors.New("未核实参考音频接收，未提交生成")
		}
	}
	if err = c.Submit(ctx, job); err != nil {
		if errors.Is(err, comfyui.ErrSubmissionUnknown) {
			out["state"] = "unknown"
			out["next"] = "请查询原任务，勿重复提交"
		}
		return out, err
	}
	out["state"] = "submitted"
	return out, nil
}

func resume(ctx context.Context, p options) (result, error) {
	var t receipt
	if err := ownerio.LoadJSON(p.ticket, &t); err != nil {
		return nil, errors.New("请检查任务文件")
	}
	ref, err := comfyui.NewJobRef(t.Key, "10")
	if err != nil || ref != t.Ref || t.Template == "" || pins[t.Effective.Mode] != t.Template || t.Effective.DurationSeconds <= 0 {
		return nil, errors.New("任务标识或模板不匹配")
	}
	c, err := comfyui.NewOwnedClient(t.Backend.Port, t.Backend.Verify)
	if err != nil {
		return nil, errors.New("原后端已退出或端口归属已变化，请核对原实例历史")
	}
	defer c.CloseIdleConnections()
	out := result{"job_id": ref.ID, "effective": t.Effective}
	switch p.action {
	case "status":
		status, e := c.AudioStatus(ctx, ref)
		if e != nil {
			return out, e
		}
		out["state"] = status.State
		out["count"] = status.AudioCount
	case "cancel":
		sent, e := c.Cancel(ctx, ref)
		if e != nil {
			return out, e
		}
		out["cancel_dispatched"] = sent
		out["next"] = "请用 status 确认结果"
	case "export":
		audio, e := c.FetchFLAC(ctx, ref)
		if e != nil {
			return out, e
		}
		evidence, e := verify(ctx, p.ffmpeg, t.Effective, audio)
		if e != nil {
			return out, e
		}
		if e = ownerio.Publish(p.output, audio.Data); e != nil {
			return out, e
		}
		out["bytes"] = len(audio.Data)
		out["sha256"] = audio.SHA256
		out["seconds"] = evidence.Duration.Seconds()
		out["sample_rate"] = evidence.SampleRate
		out["file"] = p.output
	}
	return out, nil
}

func verify(ctx context.Context, ffmpeg string, e stationyue.Effective, a comfyui.FLAC) (mediadecode.FLACEvidence, error) {
	var empty mediadecode.FLACEvidence
	exe, err := filepath.Abs(ffmpeg)
	if err != nil {
		return empty, err
	}
	dir, err := os.MkdirTemp("", "yue-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "song.flac")
	if err = os.WriteFile(path, a.Data, 0600); err != nil {
		return empty, err
	}
	limit := math.Ceil((e.DurationSeconds+1)*192000) * 8 * 2
	if limit >= float64(math.MaxInt64) {
		return empty, errors.New("时长超出解码范围")
	}
	evidence, err := mediadecode.VerifyFLAC(ctx, path, mediadecode.FLACVerificationOptions{FFmpegPath: exe, MaxInputBytes: 256 << 20, MaxDecodedPCMBytes: int64(limit), MaxSampleRate: 192000, MaxChannels: 8})
	if err != nil || evidence.SHA256 != a.SHA256 {
		return empty, errors.New("请检查 FFmpeg 和 FLAC 完整性")
	}
	precision := 1 / float64(evidence.SampleRate)
	check, err := stationyue.ValidateDuration(evidence.Duration.Seconds(), e.DurationSeconds, e.MinDurationSeconds, &precision)
	if err != nil || !check.Accepted {
		return empty, errors.New("成品时长与任务参数不一致")
	}
	return evidence, nil
}

func execute(p options) (result, error) {
	ctx := context.Background()
	if p.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.timeout)
		defer cancel()
	}
	if p.action == "plan" || p.action == "run" {
		return submit(ctx, p)
	}
	return resume(ctx, p)
}
func prompt(reader *bufio.Reader) ([]string, error) {
	ask := func(label string) string {
		fmt.Print(label)
		s, _ := reader.ReadString('\n')
		return strings.Trim(strings.TrimSpace(s), "\"")
	}
	action := map[string]string{"1": "plan", "2": "run", "3": "status", "4": "cancel", "5": "export"}[ask("YuE 作曲  1 预检  2 提交  3 查询  4 取消  5 导出 ")]
	if action == "" {
		return nil, errors.New("请选择 1 至 5")
	}
	args := []string{action}
	if action == "plan" || action == "run" {
		args = append(args, "--inputs", ask("作曲参数 JSON 路径 "))
		if port := ask("本机端口（默认 8188） "); port != "" {
			args = append(args, "--port", port)
		}
		if ref := ask("翻唱参考 WAV（原创留空） "); ref != "" {
			args = append(args, "--reference", ref)
		}
	}
	if action != "plan" {
		args = append(args, "--ticket", ask("任务文件路径（提交时填写新文件） "))
	}
	if action == "export" {
		args = append(args, "--output", ask("新的 FLAC 文件 "), "--ffmpeg", ask("ffmpeg.exe 路径 "))
	}
	return args, nil
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--offline-check" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(1)
		}
		for mode, name := range map[stationyue.Mode]string{stationyue.ModeOriginal: "audio_yue2_text_to_music.json", stationyue.ModeCover: "audio_yue2_music_cover.json"} {
			b, err := workflow.ReadRegular(filepath.Join(filepath.Dir(exe), "workflows", name), 1<<20)
			if err != nil || !json.Valid(b) || workflow.Digest(b) != pins[mode] {
				fmt.Fprintln(os.Stderr, "工作流核对失败", name)
				os.Exit(1)
			}
		}
		fmt.Println(`{"component":"yue","offline":true}`)
		return
	}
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

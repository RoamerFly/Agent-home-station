// Tool.exe is a local owner's CLI. It cannot resume or deliver station jobs.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/voiceregistry"
)

type options struct {
	action, config, out, id, text, lang, job string
	speed                                    float64
	timeout                                  time.Duration
}
type result map[string]any

func parse(args []string) (options, error) {
	var o options
	f := flag.NewFlagSet("Tool.exe", flag.ContinueOnError)
	f.Usage = func() {
		fmt.Fprintln(os.Stderr, "用法 Tool.exe register|voices|synthesize|status|cancel --config <登记文件> [参数]，详见 README.md")
		f.PrintDefaults()
	}
	if len(args) == 0 {
		return o, flag.ErrHelp
	}
	o.action = args[0]
	f.StringVar(&o.config, "config", "", "本人指定的登记文件，register 时为草稿")
	switch o.action {
	case "voices":
	case "register":
		f.StringVar(&o.out, "output", "", "新登记文件")
	case "status", "cancel":
		f.StringVar(&o.job, "job", "", "本机任务编号")
	case "synthesize":
		f.StringVar(&o.id, "voice", "", "精确声线编号")
		f.StringVar(&o.text, "text", "", "合成文字")
		f.StringVar(&o.lang, "language", "", "文字语言，默认使用登记值")
		f.Float64Var(&o.speed, "speed", 1, "语速")
		f.DurationVar(&o.timeout, "timeout", 5*time.Minute, "等待时长，如 10m，0 表示无超时")
		f.StringVar(&o.out, "output", "", "新的 WAV 文件")
	case "-h", "--help", "help":
		f.Usage()
		return o, flag.ErrHelp
	default:
		f.Usage()
		return o, errors.New("未知操作")
	}
	if err := f.Parse(args[1:]); err != nil {
		return o, err
	}
	if f.NArg() != 0 || o.config == "" {
		return o, errors.New("请指定 --config 并检查参数")
	}
	var err error
	o.config, err = filepath.Abs(o.config)
	if err != nil {
		return o, err
	}
	if o.action == "register" || o.action == "synthesize" {
		if o.out == "" {
			return o, errors.New("请指定 --output")
		}
		o.out, err = filepath.Abs(o.out)
	}
	return o, err
}

func run(o options) (result, error) {
	root := o.config + ".jobs"
	switch o.action {
	case "status", "cancel":
		s, err := ownerjob.Control(root, o.job, o.action == "cancel")
		return result{"job": s}, err
	case "register":
		return result{}, register(o.config, o.out)
	}
	r, raw, err := voiceregistry.Load(o.config, false)
	if err != nil {
		return nil, err
	}
	if o.action == "voices" {
		if err = r.Verify(o.config, false, ""); err != nil {
			return nil, err
		}
		voices := []voiceregistry.Profile{}
		for _, v := range r.Voices {
			voices = append(voices, v.View())
		}
		return result{"voices": voices, "device": r.Device}, nil
	}
	var v voiceregistry.Voice
	for _, item := range r.Voices {
		if item.ID == o.id {
			v = item
			break
		}
	}
	if v.ID == "" {
		return nil, errors.New("请指定已登记的精确声线编号")
	}
	p := v.View()
	if o.lang == "" {
		o.lang = p.Language
	}
	if o.timeout < 0 || !voiceregistry.ValidLanguage(o.lang) || strings.TrimSpace(o.text) == "" || !utf8.ValidString(o.text) || strings.ContainsRune(o.text, 0) {
		return nil, errors.New("请检查合成文本、语言和超时")
	}
	if math.IsNaN(o.speed) || o.speed < p.Min || o.speed > p.Max {
		return nil, fmt.Errorf("声线语速范围 %g 至 %g", p.Min, p.Max)
	}
	if !strings.EqualFold(filepath.Ext(o.out), ".wav") {
		return nil, errors.New("输出须为 WAV")
	}
	if _, err = os.Lstat(o.out); !os.IsNotExist(err) {
		return nil, errors.New("输出已存在或无法访问")
	}
	if err = r.Verify(o.config, false, o.id); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(filepath.Dir(o.out), ".speech-")
	if err != nil {
		return nil, errors.New("请指定可写的输出目录")
	}
	defer os.RemoveAll(work)
	j, s, err := ownerjob.Start(root)
	if err != nil {
		return nil, errors.New("无法在登记文件旁创建任务")
	}
	defer j.Close()
	fmt.Fprintln(os.Stderr, "job_id", s.ID)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if o.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	ctx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	go j.Watch(ctx, interrupt)
	output := filepath.Join(work, "speech.wav")
	receipt, err := infer(ctx, r, v, o, output)
	if err == nil && r.Verify(o.config, false, v.ID) != nil {
		err = errors.New("声线资源已变化，已停止交付")
	}
	var publish func() error
	if err == nil {
		publish = func() error {
			data, e := os.ReadFile(o.config)
			if e != nil || !bytes.Equal(data, raw) {
				return errors.New("声线或登记已变化，已停止交付")
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			src, e := windows.UTF16PtrFromString(output)
			if e != nil {
				return e
			}
			dest, e := windows.UTF16PtrFromString(o.out)
			if e != nil {
				return e
			}
			if e = windows.MoveFile(src, dest); e != nil {
				return errors.New("无法保存成品，请检查目标位置")
			}
			return nil
		}
	}
	state, endErr := j.Finish(receipt.SHA256, publish)
	res := result{"job": state}
	if state.State == "cancelled" {
		return res, errors.Join(errors.New("已取消合成"), endErr)
	}
	if err != nil || endErr != nil {
		return res, errors.Join(err, endErr)
	}
	res["seconds"] = receipt.Seconds
	res["sample_rate"] = receipt.SampleRate
	res["voice_id"] = o.id
	res["speed"] = o.speed
	res["text_language"] = o.lang
	return res, nil
}

func infer(ctx context.Context, r voiceregistry.Registration, v voiceregistry.Voice, o options, out string) (mediaspec.GPTSoVITSResult, error) {
	var q mediaspec.GPTSoVITSResult
	params := filepath.Join(filepath.Dir(out), "parameters.json")
	b, err := json.Marshal(result{"speed_factor": o.speed})
	if err != nil {
		return q, err
	}
	if err = os.WriteFile(params, b, 0600); err != nil {
		return q, errors.New("无法写入合成参数")
	}
	args := []string{"-I", "-B", "-X", "utf8", r.Runner, "--project", r.Project, "--models", r.BaseModels, "--gpt", v.GPT, "--sovits", v.SoVITS, "--reference", v.Reference, "--prompt-text-file", v.Prompt, "--text=" + o.text, "--text-lang", o.lang, "--prompt-lang", v.PromptLanguage, "--device", r.Device, "--version", "v2", "--parameters", params, "--output", out}
	if r.Packages != "" {
		args = append(args, "--packages", r.Packages)
	}
	if r.Device == "cpu" {
		args = append(args, "--no-half")
	}
	cmd := exec.CommandContext(ctx, r.Python, args...)
	cmd.Dir = filepath.Dir(out)
	cmd.Env = append(os.Environ(), "NLTK_DATA="+r.NLTKData, "PATH="+r.Media+";"+os.Getenv("PATH"), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1")
	cmd.WaitDelay = 2 * time.Second
	log, err := cmd.Output()
	if ctx.Err() != nil {
		return q, ctx.Err()
	}
	if err != nil {
		return q, errors.New("合成失败，请检查 GPT-SoVITS v2、专用 Python、设备和模型")
	}
	log = bytes.TrimSpace(log)
	prompt, err := voiceregistry.PromptText(v.Prompt)
	if err != nil || strictjson.DecodeKnownFields(log[bytes.LastIndexByte(log, '\n')+1:], &q) != nil ||
		!strings.EqualFold(q.Output, out) || !strings.EqualFold(q.GPT, v.GPT) || !strings.EqualFold(q.SoVITS, v.SoVITS) || q.GPTSHA256 != v.GPTSHA256 || q.SoVITSSHA256 != v.SoVITSSHA256 ||
		q.ReferenceSHA256 != v.ReferenceSHA256 || q.PromptSHA256 != mediaspec.SpeechSHA256([]byte(prompt)) || q.TextSHA256 != mediaspec.SpeechSHA256([]byte(o.text)) || q.Device != r.Device || q.Version != "v2" || q.WeChatSends != 0 {
		return q, errors.New("声线、文本或运行器回执不匹配")
	}
	st, err := os.Lstat(out)
	if err != nil || !st.Mode().IsRegular() {
		return q, errors.New("未返回音频文件")
	}
	wav, err := os.ReadFile(out)
	if err != nil {
		return q, errors.New("音频不可读")
	}
	rate, duration, err := mediaspec.PCM16WAVInfo(wav)
	if err != nil || rate < 8000 || rate > 192000 || rate != q.SampleRate || math.Abs(q.Seconds-duration) > 1e-8 || mediaspec.SpeechSHA256(wav) != q.SHA256 {
		return q, errors.New("音频校验未通过")
	}
	return q, nil
}

func main() {
	args := os.Args[1:]
	interactive := len(args) == 0
	in := bufio.NewReader(os.Stdin)
	if interactive {
		ask := func(label string) string {
			fmt.Print(label)
			s, _ := in.ReadString('\n')
			return strings.Trim(strings.TrimSpace(s), "\"")
		}
		config := ask("登记 JSON 文件路径（可拖入） ")
		action := ask("回车列出声线，输入 1 合成，输入 2 从草稿登记 ")
		args = []string{"voices", "--config", config}
		switch action {
		case "1":
			args[0] = "synthesize"
			args = append(args, "--voice", ask("声线编号 "), "--text", ask("文字 "), "--output", ask("输出 WAV 路径 "))
		case "2":
			args[0] = "register"
			args = append(args, "--output", ask("同目录新登记文件路径 "))
		}
	}
	o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	var res result
	if err == nil {
		res, err = run(o)
	}
	if res == nil {
		res = result{}
	}
	res["ok"] = err == nil
	if err != nil {
		res["error"] = err.Error()
	}
	enc := json.NewEncoder(os.Stdout)
	if interactive {
		enc.SetIndent("", "  ")
	}
	if enc.Encode(res) != nil {
		os.Exit(1)
	}
	if interactive {
		fmt.Print("按回车关闭。")
		in.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

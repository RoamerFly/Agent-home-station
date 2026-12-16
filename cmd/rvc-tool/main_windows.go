// Windows owner entry point. The hosted broker remains separate.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/rvcregistry"
)

type result map[string]any

type options struct {
	action, config, input, output, id, version, model, device, method, job string
	pitch, resample                                                        int
	rate, rms, protect                                                     float64
	timeout                                                                time.Duration
	tta                                                                    bool
	params                                                                 []string
}

func parse(args []string) (options, error) {
	var o options
	f := flag.NewFlagSet("Tool.exe", flag.ContinueOnError)
	f.Usage = func() {
		fmt.Fprintln(os.Stderr, "Tool.exe voices|convert|separate|status|cancel --config rvc.json [参数]")
		f.PrintDefaults()
	}
	o.action = args[0]
	f.StringVar(&o.config, "config", "", "本机配置文件")
	switch o.action {
	case "voices":
	case "status", "cancel":
		f.StringVar(&o.job, "job", "", "任务编号")
	case "convert", "separate":
		f.StringVar(&o.input, "input", "", "输入音频文件")
		f.StringVar(&o.output, "output", "", "新 WAV 文件或分离输出目录")
		f.DurationVar(&o.timeout, "timeout", 0, "等待时长，例如 15m，默认无超时")
		if o.action == "convert" {
			f.StringVar(&o.id, "voice", "", "登记的声线 ID")
			f.StringVar(&o.version, "version", "", "指定 voices 返回的声线版本")
			f.IntVar(&o.pitch, "pitch", 0, "升降半音数")
			f.IntVar(&o.resample, "resample-sr", 0, "重采样频率")
			f.StringVar(&o.method, "f0-method", "rmvpe", "rmvpe 或 pm")
			f.Float64Var(&o.rate, "index-rate", 0.75, "索引比例，无索引时请明确指定 0")
			f.Float64Var(&o.rms, "rms-mix-rate", 1, "响度混合比例")
			f.Float64Var(&o.protect, "protect", 0.33, "保护系数")
		} else {
			f.StringVar(&o.model, "model", "MGM_MAIN_v4.pth", "已下载的分离模型名")
			f.StringVar(&o.device, "device", "auto", "auto、cuda 或 cpu")
			f.BoolVar(&o.tta, "tta", false, "启用测试时增强")
			f.Func("param", "pymss 推理参数 key=value，可重复", func(s string) error {
				k, v, ok := strings.Cut(s, "=")
				if !ok || k == "" || v == "" {
					return errors.New("请用 key=value")
				}
				o.params = append(o.params, s)
				return nil
			})
		}
	case "help", "--help", "-h":
		f.Usage()
		return o, flag.ErrHelp
	default:
		f.Usage()
		return o, errors.New("未知操作")
	}
	if err := f.Parse(args[1:]); err != nil {
		return o, err
	}
	if f.NArg() != 0 || o.config == "" || o.timeout < 0 {
		return o, errors.New("请检查参数和配置位置")
	}
	paths := []*string{&o.config}
	if o.action == "convert" || o.action == "separate" {
		paths = append(paths, &o.input, &o.output)
	}
	for _, p := range paths {
		if *p == "" {
			return o, errors.New("缺少路径")
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			return o, err
		}
		*p = abs
	}
	return o, nil
}

// pymss.cli normally tries downloading missing resources. Resolve the complete
// installed model first and reject a missing companion file locally.
const separation = `import sys, os
sys.path.insert(0, os.path.join(os.getcwd(), "tools"))
from pymss import cli
def local_only(*args, **kwargs):
    raise FileNotFoundError("local separation model incomplete")
cli.download_model = local_only
raise SystemExit(cli.main())
`
const conversion = `import sys, os, runpy
sys.path.insert(0, os.getcwd())
runpy.run_module("infer.cli", run_name="__main__")
`

func (o options) arguments(c rvcregistry.Settings, target string) ([]string, rvcregistry.Voice, string, error) {
	var v rvcregistry.Voice
	args := []string{"-I", "-B", "-X", "utf8", "-c"}
	if o.action == "separate" {
		if o.model == "" || !filepath.IsLocal(o.model) || filepath.Base(o.model) != o.model || strings.HasPrefix(o.model, "-") || strings.Contains(o.model, ":") || c.Separation == "" {
			return nil, v, "", errors.New("请指定已安装的分离模型名称和目录")
		}
		if st, err := os.Stat(c.Separation); err != nil || !st.IsDir() {
			return nil, v, "", errors.New("找不到分离模型目录")
		}
		args = append(args, separation, "infer", o.model, "--model-dir", c.Separation, "--input", o.input, "--output", target, "--device", o.device, "--format", "wav", "--wav-bit-depth", "PCM_16")
		if o.tta {
			args = append(args, "--tta")
		}
		for _, p := range o.params {
			args = append(args, "--param", p)
		}
		return args, v, "", nil
	}
	for _, row := range c.Profiles {
		if row.ID == o.id {
			v = row
			break
		}
	}
	if v.ID == "" {
		return nil, v, "", errors.New("找不到指定声线，请用 voices 查看")
	}
	if v.Index == "" && o.rate != 0 {
		return nil, v, "", errors.New("未登记索引，请补上索引或指定 --index-rate 0")
	}
	if !(o.rate >= 0 && o.rate <= 1 && o.rms >= 0 && o.rms <= 1 && o.protect >= 0 && o.protect <= 0.5) || o.resample != 0 && o.resample < 16000 || o.method != "pm" && o.method != "rmvpe" {
		return nil, v, "", errors.New("请检查索引、响度、保护、重采样或音高参数")
	}
	version, err := v.Version()
	if err != nil {
		return nil, v, "", err
	}
	if o.version != "" && o.version != version {
		return nil, v, "", errors.New("指定声线版本与当前资源不符")
	}
	args = append(args, conversion, "--model", v.Model, "--speaker-id", strconv.Itoa(v.Speaker), "--input", o.input, "--output", target, "--format", "wav", "--pitch", strconv.Itoa(o.pitch), "--resample-sr", strconv.Itoa(o.resample), "--f0-method", o.method, "--index-rate", fmt.Sprint(o.rate), "--rms-mix-rate", fmt.Sprint(o.rms), "--protect", fmt.Sprint(o.protect))
	if o.rate > 0 {
		args = append(args, "--index", v.Index)
	}
	return args, v, version, nil
}

func run(o options) (result, error) {
	root := o.config + ".jobs"
	if o.action == "status" || o.action == "cancel" {
		s, err := ownerjob.Control(root, o.job, o.action == "cancel")
		return result{"job": s}, err
	}
	c, raw, err := rvcregistry.Load(o.config)
	if err != nil {
		return nil, err
	}
	if o.action == "voices" {
		rows := []result{}
		for _, v := range c.Profiles {
			ver, err := v.Version()
			if err != nil {
				return nil, err
			}
			rows = append(rows, result{"id": v.ID, "version": ver, "speaker_id": v.Speaker, "has_index": v.Index != ""})
		}
		return result{"voices": rows}, nil
	}
	if _, err = os.Lstat(o.output); !os.IsNotExist(err) {
		return nil, errors.New("输出位置已存在或不可用")
	}
	input, err := rvcregistry.FileHash(o.input)
	if err != nil {
		return nil, errors.New("请选择可读取的音频文件")
	}
	if o.action == "convert" && !strings.EqualFold(filepath.Ext(o.output), ".wav") {
		return nil, errors.New("请指定新的 WAV 文件")
	}
	work, err := os.MkdirTemp(filepath.Dir(o.output), ".rvc-")
	if err != nil {
		return nil, errors.New("输出父目录不可写")
	}
	defer os.RemoveAll(work)
	target := filepath.Join(work, "converted.wav")
	if o.action == "separate" {
		target = filepath.Join(work, "stems")
		if err = os.Mkdir(target, 0700); err != nil {
			return nil, err
		}
	}
	args, v, version, err := o.arguments(c, target)
	if err != nil {
		return nil, err
	}
	j, s, err := ownerjob.Start(root)
	if err != nil {
		return nil, errors.New("无法在配置旁创建本地任务")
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
	cmd := exec.CommandContext(ctx, c.Python, args...)
	cmd.Dir = c.Project
	cmd.Env = append(os.Environ(), "PATH="+c.Project+";"+os.Getenv("PATH"), "HF_HUB_OFFLINE=1")
	cmd.WaitDelay = 2 * time.Second
	var outputs []result
	if err = cmd.Run(); ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil {
		if v.ID != "" {
			err = errors.New("换声失败，请核对 RVC 工程、设备和声线文件")
		} else {
			err = errors.New("分离失败，请检查本地模型及配套文件、pymss 和设备")
		}
	} else {
		outputs, err = inspect(target, filepath.Base(o.output), o.action == "separate")
	}
	if err == nil {
		if now, e := rvcregistry.FileHash(o.input); e != nil || now != input {
			err = errors.New("输入文件已变化")
		}
		if v.ID != "" {
			if now, e := v.Version(); e != nil || now != version {
				err = errors.New("声线版本已变化")
			}
		}
	}
	var publish func() error
	var sha string
	if err == nil {
		if v.ID != "" {
			sha = outputs[0]["sha256"].(string)
		} else {
			manifest, _ := json.Marshal(outputs)
			sha = mediaspec.SpeechSHA256(manifest)
		}
		publish = func() error {
			data, e := os.ReadFile(o.config)
			if e != nil || !bytes.Equal(data, raw) {
				return errors.New("配置已变化")
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			src, e := windows.UTF16PtrFromString(target)
			if e != nil {
				return e
			}
			dst, e := windows.UTF16PtrFromString(o.output)
			if e != nil {
				return e
			}
			if windows.MoveFile(src, dst) != nil {
				return errors.New("无法保存成品，未覆盖现有文件")
			}
			return nil
		}
	}
	state, endErr := j.Finish(sha, publish)
	res := result{"job": state}
	if state.State == "cancelled" {
		return res, errors.Join(errors.New("任务已取消"), endErr)
	}
	if err != nil || endErr != nil {
		return res, errors.Join(err, endErr)
	}
	res["files"] = outputs
	res["input_sha256"] = input
	if v.ID != "" {
		res["voice_id"] = v.ID
		res["version"] = version
		res["speaker_id"] = v.Speaker
		res["pitch"] = o.pitch
		res["index_rate"] = o.rate
	} else {
		res["model"] = o.model
		res["device"] = o.device
	}
	return res, nil
}
func inspect(target, name string, stems bool) ([]result, error) {
	paths := []string{target}
	if stems {
		paths = nil
		files, err := os.ReadDir(target)
		if err != nil || len(files) < 2 {
			return nil, errors.New("未得到完整分轨")
		}
		for _, f := range files {
			paths = append(paths, filepath.Join(target, f.Name()))
		}
	}
	var outputs []result
	for _, path := range paths {
		if stems {
			name = filepath.Base(path)
		}
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".wav") {
			return nil, errors.New("输出文件类型不符")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.New("输出文件不可读")
		}
		rate, seconds, err := mediaspec.PCM16WAVInfo(data)
		if err != nil {
			return nil, errors.New("结果须为有效 PCM16 WAV")
		}
		outputs = append(outputs, result{"file": name, "sha256": mediaspec.SpeechSHA256(data), "sample_rate": rate, "seconds": seconds})
	}
	return outputs, nil
}
func main() {
	args := os.Args[1:]
	interactive := len(args) == 0
	reader := bufio.NewReader(os.Stdin)
	if interactive {
		ask := func(label string) string {
			fmt.Print(label)
			s, _ := reader.ReadString('\n')
			return strings.Trim(strings.TrimSpace(s), "\"")
		}
		config := ask("请拖入本机配置 JSON ")
		args = []string{"voices", "--config", config}
		switch ask("回车查看声线，输入 1 换声，输入 2 分离 ") {
		case "1":
			args[0] = "convert"
			args = append(args, "--voice", ask("声线 ID "), "--input", ask("输入音频 "), "--output", ask("新的 WAV 路径 "))
			if s := ask("索引比例（默认 0.75，无索引填 0） "); s != "" {
				args = append(args, "--index-rate", s)
			}
		case "2":
			args[0] = "separate"
			args = append(args, "--input", ask("输入音频 "), "--output", ask("新的输出文件夹 "))
			if s := ask("分离模型（回车使用 MGM_MAIN_v4.pth） "); s != "" {
				args = append(args, "--model", s)
			}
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
		reader.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

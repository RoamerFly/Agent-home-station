// Tool.exe runs one local audio.cpp operation. It never searches for station
// credentials, starts a web server, or sends the resulting media.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/strictjson"
)

type settings struct {
	Engine     string `json:"engine"`
	Models     string `json:"models"`
	Phonemizer string `json:"phonemizer"`
	TTS        string `json:"tts_model"`
	ASR        string `json:"asr_model"`
}
type options struct {
	chunkMode, vadModel string
	chunkSeconds        float64
	settings
	action, config, model, family, backend, language, voice, text, input, output string
	speed                                                                        float64
	threads                                                                      int
	timeout                                                                      time.Duration
}
type response = map[string]any

func parse(args []string) (options, error) {
	var p options
	if len(args) == 0 {
		return p, errors.New("请选择 models、synthesize 或 transcribe")
	}
	p.action = args[0]
	f := flag.NewFlagSet(p.action, flag.ContinueOnError)
	f.StringVar(&p.config, "config", "", "资源配置文件")
	f.StringVar(&p.Engine, "engine", "", "含 audiocpp_cli.exe 和依赖的目录")
	f.StringVar(&p.Models, "models", "", "GGUF 模型目录")
	f.StringVar(&p.Phonemizer, "phonemizer", "", "eSpeak NG 发音器目录")
	switch p.action {
	case "models":
	case "synthesize", "transcribe":
		f.StringVar(&p.model, "model", "", "指定模型文件，支持相对模型目录的路径")
		f.StringVar(&p.family, "family", "", "模型家族，默认 kokoro_tts 或 sense_asr")
		f.StringVar(&p.backend, "backend", "cpu", "引擎后端，如 cpu、cuda 或 best")
		f.StringVar(&p.language, "language", "", "语言代码，合成默认 zh，转写默认自动")
		f.IntVar(&p.threads, "threads", 4, "引擎工作线程")
		f.DurationVar(&p.timeout, "timeout", 5*time.Minute, "单次运行超时")
		f.StringVar(&p.output, "output", "", "新建 WAV 或转写文本文件")
		if p.action == "synthesize" {
			f.StringVar(&p.voice, "voice", "", "内置声线 ID")
			f.StringVar(&p.text, "text", "", "合成文本")
			f.Float64Var(&p.speed, "speed", 1, "语速")
		} else {
			f.StringVar(&p.input, "input", "", "待转写 WAV")
			f.StringVar(&p.chunkMode, "chunk-mode", "", "SenseVoice 分段方式 fixed、none、auto 或 vad")
			f.Float64Var(&p.chunkSeconds, "chunk-seconds", 30, "SenseVoice 每段秒数")
			f.StringVar(&p.vadModel, "vad-model", "", "VAD 模型路径，相对路径从模型目录解析")
		}
	default:
		return p, errors.New("未知操作，请选择 models、synthesize 或 transcribe")
	}
	if err := f.Parse(args[1:]); err != nil {
		return p, err
	}
	if f.NArg() != 0 {
		return p, errors.New("存在无法识别的位置参数")
	}
	return p, nil
}

func resolve(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

func (p *options) configure(root string) error {
	cfg := settings{Engine: "runtime/engine", Models: "models", Phonemizer: "runtime/phonemizer"}
	if p.config != "" {
		path, err := filepath.Abs(p.config)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
		if _, err = strictjson.Decode(raw); err != nil || strictjson.DecodeKnownFields(raw, &cfg) != nil {
			return errors.New("资源配置 JSON 无效")
		}
		root = filepath.Dir(path)
	}
	for field, value := range map[*string]string{&p.Engine: cfg.Engine, &p.Models: cfg.Models, &p.Phonemizer: cfg.Phonemizer} {
		if *field == "" {
			*field = resolve(root, value)
		} else {
			path, err := filepath.Abs(*field)
			if err != nil {
				return err
			}
			*field = path
		}
	}
	p.TTS, p.ASR = cfg.TTS, cfg.ASR
	return nil
}

func regular(path string) bool { st, err := os.Stat(path); return err == nil && st.Mode().IsRegular() }
func (p options) phonemizerReady() bool {
	st, err := os.Stat(filepath.Join(p.Phonemizer, "espeak-ng-data"))
	return err == nil && st.IsDir() && regular(filepath.Join(p.Phonemizer, "libespeak-ng.dll"))
}

func inventory(root string) ([]string, error) {
	names := []string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".gguf") {
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			names = append(names, filepath.ToSlash(name))
		}
		return nil
	})
	return names, err
}

func (p options) selectModel() (string, error) {
	name := p.model
	if name == "" {
		prefix := "kokoro-"
		name = p.TTS
		if p.action == "transcribe" {
			name = p.ASR
			prefix = "sensevoice-"
		}
		if name == "" {
			if p.family != "" {
				return "", errors.New("指定模型家族时请一并选择模型文件")
			}
			names, err := inventory(p.Models)
			if err != nil {
				return "", err
			}
			for _, item := range names {
				if strings.HasPrefix(strings.ToLower(filepath.Base(item)), prefix) {
					if name != "" {
						return "", errors.New("存在多个匹配的模型，请用 --model 选择")
					}
					name = item
				}
			}
		}
	}
	path := resolve(p.Models, name)
	if name == "" || !strings.EqualFold(filepath.Ext(path), ".gguf") || !regular(path) {
		return "", errors.New("找不到所需的 GGUF 模型，请用 models 查看目录或用 --model 指定")
	}
	return path, nil
}

func run(p options) (response, error) {
	engine := filepath.Join(p.Engine, "audiocpp_cli.exe")
	if p.action == "models" {
		names, err := inventory(p.Models)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return response{"models": names, "engine_available": regular(engine), "phonemizer_available": p.phonemizerReady(), "models_available": err == nil}, nil
	}
	if !regular(engine) {
		return nil, errors.New("找不到 audiocpp_cli.exe，请用 --engine 指定完整引擎目录")
	}
	if p.threads < 1 || p.timeout <= 0 || !slices.Contains([]string{"cpu", "cuda", "hip", "rocm", "vulkan", "metal", "webgpu", "best"}, p.backend) {
		return nil, errors.New("线程数、超时或后端配置无效")
	}
	model, err := p.selectModel()
	if err != nil {
		return nil, err
	}
	task, ext := "asr", ".txt"
	extra := []string{}
	if p.action == "synthesize" {
		task, ext = "tts", ".wav"
		if p.family == "" {
			p.family = "kokoro_tts"
		}
		if strings.TrimSpace(p.text) == "" || !(p.speed > 0) || math.IsInf(p.speed, 0) || p.output == "" {
			return nil, errors.New("请指定文本、正数语速和新建 WAV 的路径")
		}
		if p.language == "" {
			p.language = "zh"
		}
		if p.family == "kokoro_tts" {
			if !p.phonemizerReady() {
				return nil, errors.New("请通过 --phonemizer 指定含 libespeak-ng.dll 和 espeak-ng-data 的目录")
			}
			if p.voice == "" && p.language == "zh" {
				p.voice = "zf_xiaobei"
			}
		}
		extra = append(extra, "--text", p.text, "--out-format", "pcm16")
		speed := strconv.FormatFloat(p.speed, 'g', -1, 64)
		if p.family == "kokoro_tts" {
			extra = append(extra, "--request-option", "speed="+speed)
		} else {
			extra = append(extra, "--speaking-rate", speed)
		}
		if p.voice != "" {
			extra = append(extra, "--voice-id", p.voice)
		}
	} else {
		if p.family == "" {
			p.family = "sense_asr"
		}
		if p.family == "sense_asr" {
			if p.chunkMode == "" {
				p.chunkMode = "fixed"
				if p.vadModel != "" {
					p.chunkMode = "vad"
				}
			}
			if !(p.chunkSeconds > 0) || math.IsInf(p.chunkSeconds, 0) || !slices.Contains([]string{"fixed", "none", "auto", "vad"}, p.chunkMode) {
				return nil, errors.New("请指定有效分段方式与分段秒数")
			}
			if p.vadModel != "" {
				if p.chunkMode != "vad" && p.chunkMode != "auto" {
					return nil, errors.New("VAD 模型仅用于 vad 或 auto 分段")
				}
				vad := resolve(p.Models, p.vadModel)
				if _, err := os.Stat(vad); err != nil {
					return nil, errors.New("找不到 VAD 模型")
				}
				extra = append(extra, "--session-option", "vad_model_path="+vad)
			}
			extra = append(extra, "--request-option", "audio_chunk_mode="+p.chunkMode, "--request-option", "audio_chunk_duration_sec="+strconv.FormatFloat(p.chunkSeconds, 'g', -1, 64))
		} else if p.vadModel != "" || p.chunkMode != "" || p.chunkSeconds != 30 {
			return nil, errors.New("当前模型家族不支持 SenseVoice 分段参数")
		}
		input, err := filepath.Abs(p.input)
		if err != nil || !regular(input) || !strings.EqualFold(filepath.Ext(input), ".wav") {
			return nil, errors.New("请提供待转写的 WAV 文件")
		}
		extra = append(extra, "--audio", input)
	}
	if p.language != "" {
		extra = append(extra, "--language", p.language)
	}
	parent := ""
	if p.output != "" {
		if !strings.EqualFold(filepath.Ext(p.output), ext) {
			return nil, fmt.Errorf("请使用 %s 输出文件", ext)
		}
		p.output, err = filepath.Abs(p.output)
		if err != nil {
			return nil, err
		}
		if _, err = os.Lstat(p.output); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("输出已存在或不可访问，请选择新文件")
		}
		parent = filepath.Dir(p.output)
	}
	tmp, err := os.MkdirTemp(parent, ".audio-task-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	output := filepath.Join(tmp, "result"+ext)
	if task == "tts" {
		extra = append(extra, "--out", output)
	} else {
		extra = append(extra, "--text-out", output)
	}
	args := []string{"--task", task, "--family", p.family, "--model", model, "--backend", p.backend, "--threads", strconv.Itoa(p.threads), "--mode", "offline"}
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, engine, append(args, extra...)...)
	cmd.Dir = p.Engine
	cmd.Env = os.Environ()
	if p.phonemizerReady() {
		cmd.Env = append(cmd.Env, "PATH="+p.Phonemizer+";"+os.Getenv("PATH"), "ESPEAK_DATA_PATH="+filepath.Join(p.Phonemizer, "espeak-ng-data"))
	}
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("audio.cpp 运行失败，请检查模型、运行库和参数。%w", err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		return nil, errors.New("引擎未返回输出文件")
	}
	result := response{"task": task, "family": p.family, "model": filepath.Base(model), "backend": p.backend, "threads": p.threads, "bytes": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
	if task == "tts" {
		rate, seconds, err := mediaspec.PCM16WAVInfo(data)
		if err != nil || seconds <= 0 {
			return nil, errors.New("引擎未返回有效的 PCM16 WAV")
		}
		result["sample_rate"], result["seconds"], result["voice"], result["speed"] = rate, seconds, p.voice, p.speed
	} else {
		if !utf8.Valid(data) {
			return nil, errors.New("无法读取引擎返回的 UTF-8 转写")
		}
		result["text"] = strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
		result["untrusted_external_content"] = true
		if p.family == "sense_asr" {
			result["chunk_mode"] = p.chunkMode
			if p.chunkMode != "none" {
				result["chunk_seconds"] = p.chunkSeconds
			}
		}
	}
	if p.output != "" {
		src, err := windows.UTF16PtrFromString(output)
		if err != nil {
			return nil, err
		}
		dst, err := windows.UTF16PtrFromString(p.output)
		if err != nil {
			return nil, err
		}
		if err = windows.MoveFile(src, dst); err != nil {
			return nil, err
		}
		result["file"] = p.output
	}
	return result, nil
}

func prompt(reader *bufio.Reader) []string {
	ask := func(label string) string {
		fmt.Print(label + " ")
		text, _ := reader.ReadString('\n')
		return strings.Trim(strings.TrimSpace(text), "\"")
	}
	action := map[string]string{"1": "models", "2": "synthesize", "3": "transcribe"}[ask("1 查看模型   2 文字转语音   3 语音转文字\n请选择")]
	args := []string{action}
	if config := ask("配置 JSON 文件（回车使用工具旁的资源）"); config != "" {
		args = append(args, "--config", config)
	}
	if action == "synthesize" {
		args = append(args, "--text", ask("要朗读的文字"), "--output", ask("新建 WAV 文件路径"))
	}
	if action == "transcribe" {
		args = append(args, "--input", ask("待转写 WAV 文件路径"))
	}
	return args
}

func main() {
	args := os.Args[1:]
	interactive := len(args) == 0
	reader := bufio.NewReader(os.Stdin)
	if interactive {
		args = prompt(reader)
	}
	p, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err == nil {
		var exe string
		exe, err = os.Executable()
		if err == nil {
			err = p.configure(filepath.Dir(exe))
		}
	}
	var out response
	if err == nil {
		out, err = run(p)
	}
	if out == nil {
		out = response{}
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
		_, _ = reader.ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

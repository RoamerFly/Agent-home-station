package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

func checkInstalled(dest string, c component) error {
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return err
	}
	defer base.Close()
	group, err := workspacefs.OpenExistingDirectory(base, groupFor(c.Kind))
	if err != nil {
		return errors.New("请选择已安装该组件的组合根目录")
	}
	defer group.Close()
	unlock, err := componentrefs.Lock(group)
	if err != nil {
		return err
	}
	defer unlock()
	refs, err := componentrefs.Load(group)
	if err != nil {
		return err
	}
	if refs[c.ID].Disabled || refs[c.ID].Directory != "" {
		return errors.New("只自检已启用且安装在本组合标准位置的程序，未启动组件")
	}
	return offlineCheck(base, c)
}

// Run only a private copy made from members pinned by this installer, never
// an arbitrary installed EXE, a historical backup or owner-supplied scripts.
func offlineCheck(base *os.Root, c component) error {
	if c.Kind == "station" || !safeID.MatchString(c.ID) || c.Folder != groupFor(c.Kind)+"/"+c.ID ||
		filepath.Base(c.Entrypoint) != c.Entrypoint || c.Members[c.Entrypoint].SHA256 == "" {
		return errors.New("缺少本批独立入口校验信息")
	}
	source, err := workspacefs.OpenExistingDirectory(base, filepath.FromSlash(c.Folder))
	if err != nil {
		return errors.New("未找到标准目录下的组件")
	}
	defer source.Close()
	temp, err := os.MkdirTemp("", "AgentHome-check-")
	if err != nil {
		return err
	}
	defer func() {
		if os.RemoveAll(temp) != nil {
			fmt.Println("请在程序退出后清理本次自检临时目录", temp)
		}
	}()
	scratch, err := workspacefs.OpenPath(temp)
	if err != nil {
		return err
	}
	defer scratch.Close()
	program, err := workspacefs.EnsureDirectory(scratch, c.ID)
	if err != nil {
		return err
	}
	defer program.Close()
	if err = copyMembers(source, program, c); err != nil {
		return fmt.Errorf("未启动自检。请使用对应版本的安装助手并确认临时空间充足。%w", err)
	}
	check := offlineProbe{exe: filepath.Join(program.Name(), c.Entrypoint), dir: temp}
	task, err := check.test(c.ID)
	if err != nil {
		return fmt.Errorf("%s 离线自检失败（%s）。%w", c.ID, task, err)
	}
	fmt.Printf("%s %s 离线自检通过（%s）。账号、模型和在线服务需另行核对。\n", c.ID, c.displayVersion(), task)
	return nil
}

type offlineProbe struct{ exe, dir string }

func (p offlineProbe) path(name string) string { return filepath.Join(p.dir, name) }

func (p offlineProbe) invoke(input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.exe, args...)
	cmd.Dir = p.dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 2 * time.Second
	system := os.Getenv("SystemRoot")
	cmd.Env = []string{"SystemRoot=" + system, "WINDIR=" + system, "PATH=" + filepath.Join(system, "System32"),
		"TEMP=" + p.dir, "TMP=" + p.dir, "USERPROFILE=" + p.dir, "LOCALAPPDATA=" + p.dir, "APPDATA=" + p.dir, "HOME=" + p.dir}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errors.New("自检程序超时")
	}
	if err != nil {
		return nil, fmt.Errorf("无法完成启动或样例任务。%w", err)
	}
	return out, nil
}

func (p offlineProbe) request(reply any, input string, args ...string) error {
	b, err := p.invoke(input, args...)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, reply) != nil {
		return errors.New("自检回执无法读取")
	}
	return nil
}

func (p offlineProbe) test(id string) (string, error) {
	var label string
	var ok bool
	var err error
	switch id {
	case "bilibili", "douyin", "wechat":
		label = "工作台启动及空目录工具发现"
		root := p.path("publictools")
		if err = os.Mkdir(root, 0700); err != nil {
			return label, err
		}
		var r struct {
			Application   string
			Tools, Issues []json.RawMessage
		}
		err = p.request(&r, "", "--list-tools", "--tool-root", root)
		ok = r.Application == id && r.Tools != nil && len(r.Tools) == 0 && len(r.Issues) == 0
	case "project-development":
		label = "项目文件摘要及独立任务回执"
		data := []byte("AgentHome offline sample\n")
		path := p.path("sample.txt")
		if err = os.WriteFile(path, data, 0600); err != nil {
			return label, err
		}
		const req = `{"protocol":1,"task_id":"offline-check-1","caller":"local-owner","tool":"project-development","action":"submit","operation":"project.digest","resources":["input"],"parameters":{}}`
		var r tooltask.Receipt
		err = p.request(&r, req, "--input", path, "--state", p.path("state"))
		ok = r.State == "completed" && r.TaskID == "offline-check-1" && r.Operation == "project.digest" && len(r.Artifacts) == 1 &&
			r.Artifacts[0].Bytes == int64(len(data)) && r.Artifacts[0].SHA256 == fmt.Sprintf("%x", sha256.Sum256(data))
	case "document-workshop":
		label = "随包 Python 创建并回读样例 DOCX"
		path, out := p.path("sample.txt"), p.path("result.docx")
		if err = os.WriteFile(path, []byte("OfflineSample"), 0600); err != nil {
			return label, err
		}
		var r struct{ OK bool }
		if err = p.request(&r, "", "create", "--input", path, "--output", out); err == nil && r.OK {
			r.OK = false
			err = p.request(&r, "", "verify", "--input", out, "--expect", "OfflineSample")
			ok = r.OK
		}
	case "audio-workshop":
		label = "随包 Python 裁剪样例 WAV"
		path, out := p.path("sample.wav"), p.path("result.wav")
		if err = os.WriteFile(path, samplePCM(), 0600); err != nil {
			return label, err
		}
		var r struct {
			Outputs []struct {
				SHA256       string
				Verification struct{ Frames int }
			}
		}
		err = p.request(&r, "", "--input", path, "--output", out, "--duration", "0.05")
		if err == nil && len(r.Outputs) == 1 {
			var data []byte
			data, err = os.ReadFile(out)
			ok = r.Outputs[0].Verification.Frames == 800 && r.Outputs[0].SHA256 == fmt.Sprintf("%x", sha256.Sum256(data))
		}
	case "audio-cpp":
		label = "模型目录发现"
		if err = os.WriteFile(p.path("sample.gguf"), nil, 0600); err != nil {
			return label, err
		}
		var r struct{ Models []string }
		err = p.request(&r, "", "models", "--models", p.dir)
		ok = len(r.Models) == 1 && r.Models[0] == "sample.gguf"
	case "comfyui":
		label = "读取内置工作流"
		var r struct{ Workflows []json.RawMessage }
		err = p.request(&r, "", "list")
		ok = len(r.Workflows) > 0
	case "rvc", "station-speech":
		label = "查询临时任务回执"
		const job = "0123456789abcdef0123456789abcdef"
		cfg := p.path("local.json")
		path := filepath.Join(cfg+".jobs", job)
		if err = os.MkdirAll(path, 0700); err != nil {
			return label, err
		}
		data := []byte(`{"job_id":"` + job + `","status":"completed"}`)
		if err = os.WriteFile(filepath.Join(path, "status.json"), data, 0600); err != nil {
			return label, err
		}
		var r struct {
			Job struct {
				ID     string `json:"job_id"`
				Status string
			}
		}
		err = p.request(&r, "", "status", "--config", cfg, "--job", job)
		ok = r.Job.ID == job && r.Job.Status == "completed"
	case "obs-preview", "yue":
		label = map[string]string{"obs-preview": "加载内置预览资源", "yue": "核对原创及翻唱模板"}[id]
		var r struct {
			Component string
			Offline   bool
		}
		err = p.request(&r, "", "--offline-check")
		ok = r.Component == id && r.Offline
	case "external-tools":
		label = "读取临时服务登记"
		path := p.path("services.json")
		if err = os.WriteFile(path, []byte(`{"connections":[],"mcp_servers":[]}`), 0600); err != nil {
			return label, err
		}
		var r struct{ OK bool }
		err = p.request(&r, "", "--config", path, "list")
		ok = r.OK
	case "web-search", "share-reader", "media-understanding":
		label = "随包 Python 及命令入口加载"
		var data []byte
		data, err = p.invoke("", "--help")
		marker := map[string]string{"web-search": "discover", "share-reader": "resolve", "media-understanding": "transcribe"}[id]
		ok = bytes.Contains(data, []byte("Tool.exe")) && bytes.Contains(data, []byte(marker))
	default:
		return "检查范围", errors.New("此组件尚未提供离线自检")
	}
	if err == nil && !ok {
		err = errors.New("回执与样例预期不一致")
	}
	return label, err
}

func samplePCM() []byte {
	b := make([]byte, 44+3200)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	copy(b[36:], "data")
	for offset, n := range map[int]uint32{4: uint32(len(b) - 8), 16: 16, 24: 16000, 28: 32000, 40: 3200} {
		binary.LittleEndian.PutUint32(b[offset:], n)
	}
	b[20], b[22], b[32], b[34] = 1, 1, 2, 16
	return b
}

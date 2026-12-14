package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
	"wechat-bot/internal/strictjson"
)

// Version 1 uses the station registration field names. In a standalone
// registration, relative paths are relative to the owner's JSON file.
type registration struct {
	SchemaVersion  int     `json:"schema_version"`
	Enabled        bool    `json:"enabled"`
	Project        string  `json:"project"`
	Python         string  `json:"python"`
	BaseModels     string  `json:"base_models"`
	Packages       string  `json:"packages,omitempty"`
	Runner         string  `json:"runner"`
	RunnerSHA256   string  `json:"runner_sha256"`
	Media          string  `json:"media"`
	NLTKData       string  `json:"nltk_data"`
	Device         string  `json:"device"`
	Voices         []voice `json:"voices"`
	DefaultVoiceID string  `json:"default_voice_id,omitempty"`
}

type voice struct {
	ID              string  `json:"id"`
	Label           string  `json:"label"`
	GPT             string  `json:"gpt"`
	GPTSHA256       string  `json:"gpt_sha256"`
	SoVITS          string  `json:"sovits"`
	SoVITSSHA256    string  `json:"sovits_sha256"`
	Reference       string  `json:"reference"`
	ReferenceSHA256 string  `json:"reference_sha256"`
	Prompt          string  `json:"prompt"`
	PromptSHA256    string  `json:"prompt_sha256"`
	PromptLanguage  string  `json:"prompt_language"`
	TextLanguage    string  `json:"text_language"`
	SpeedMin        float64 `json:"speed_min,omitempty"`
	SpeedMax        float64 `json:"speed_max,omitempty"`
}

type profile struct {
	ID       string  `json:"voice_id"`
	Label    string  `json:"label"`
	Language string  `json:"text_language"`
	Min      float64 `json:"speed_min"`
	Max      float64 `json:"speed_max"`
}

func (v voice) view() profile {
	if v.SpeedMin == 0 && v.SpeedMax == 0 {
		v.SpeedMin, v.SpeedMax = 0.5, 2
	}
	return profile{v.ID, v.Label, v.TextLanguage, v.SpeedMin, v.SpeedMax}
}

var voiceID = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,128}$`)
var language = regexp.MustCompile(`^(auto|(all_|auto_)?(zh|en|ja|ko|yue)|(zh|ja|ko|yue)_en)$`)

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return "", errors.New("资源不可用")
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func load(path string, draft bool) (registration, []byte, error) {
	var r registration
	b, err := os.ReadFile(path)
	if err != nil || strictjson.DecodeKnownFields(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &r) != nil || r.SchemaVersion != 1 || !r.Enabled || len(r.Voices) == 0 {
		return r, nil, errors.New("请指定已启用的版本 1 登记文件及声线")
	}
	if r.Device != "cpu" && r.Device != "cuda" {
		return r, nil, errors.New("设备应为 cpu 或 cuda")
	}
	seen := map[string]bool{}
	for _, v := range r.Voices {
		p := v.view()
		if !voiceID.MatchString(v.ID) || seen[v.ID] || strings.TrimSpace(v.Label) == "" || !language.MatchString(v.PromptLanguage) || !language.MatchString(v.TextLanguage) || p.Min <= 0 || p.Max < p.Min || p.Max > 4 {
			return r, nil, errors.New("请检查声线编号、名称、语言和速度范围")
		}
		seen[v.ID] = true
	}
	if r.DefaultVoiceID != "" && !seen[r.DefaultVoiceID] {
		return r, nil, errors.New("默认声线未登记")
	}
	if !draft {
		for _, p := range []*string{&r.Project, &r.Python, &r.BaseModels, &r.Packages, &r.Runner, &r.Media, &r.NLTKData} {
			*p = resolve(path, *p)
		}
		for i := range r.Voices {
			v := &r.Voices[i]
			for _, p := range []*string{&v.GPT, &v.SoVITS, &v.Reference, &v.Prompt} {
				*p = resolve(path, *p)
			}
		}
	}
	return r, b, nil
}

func resolve(config, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(filepath.Dir(config), path)
}

func (r *registration) verify(config string, bind bool, selected string) error {
	for _, p := range []string{r.Project, r.BaseModels, r.Media, r.NLTKData, r.Packages} {
		if p == "" && r.Packages == "" {
			continue
		}
		if st, err := os.Stat(resolve(config, p)); err != nil || !st.IsDir() {
			return errors.New("请检查项目、模型、媒体和依赖目录")
		}
	}
	if r.Project == "" || r.BaseModels == "" || r.Media == "" || r.NLTKData == "" {
		return errors.New("缺少运行目录")
	}
	if st, err := os.Stat(resolve(config, r.Python)); err != nil || !st.Mode().IsRegular() {
		return errors.New("请检查专用 Python")
	}
	check := func(name, path string, want *string) error {
		actual, err := hashFile(resolve(config, path))
		if err != nil {
			return fmt.Errorf("%s 文件缺失或无法读取", name)
		}
		if bind && *want == "" {
			*want = actual
		}
		if *want != actual {
			return fmt.Errorf("%s 摘要不匹配，请核实来源", name)
		}
		return nil
	}
	if err := check("运行器", r.Runner, &r.RunnerSHA256); err != nil {
		return err
	}
	for i := range r.Voices {
		v := &r.Voices[i]
		if selected != "" && selected != v.ID {
			continue
		}
		for _, item := range []struct {
			name, path string
			hash       *string
		}{
			{"GPT", v.GPT, &v.GPTSHA256}, {"SoVITS", v.SoVITS, &v.SoVITSSHA256}, {"参考音频", v.Reference, &v.ReferenceSHA256}, {"参考文本", v.Prompt, &v.PromptSHA256},
		} {
			if err := check(v.ID+" "+item.name, item.path, item.hash); err != nil {
				return err
			}
		}
		if _, err := promptText(resolve(config, v.Prompt)); err != nil {
			return err
		}
	}
	return nil
}
func promptText(path string) (string, error) {
	b, err := os.ReadFile(path)
	s := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if err != nil || s == "" || !utf8.ValidString(s) {
		return "", errors.New("参考文本须为非空 UTF-8")
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), nil
}

func register(config, out string) error {
	if !strings.EqualFold(filepath.Dir(config), filepath.Dir(out)) || !strings.EqualFold(filepath.Ext(out), ".json") {
		return errors.New("请在草稿同目录指定新的 JSON 文件")
	}
	r, _, err := load(config, true)
	if err != nil {
		return err
	}
	if err = r.verify(config, true, ""); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("无法创建登记文件，旧文件不会被覆盖")
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

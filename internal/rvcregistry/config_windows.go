// Package rvcregistry shares RVC configuration and Voice Version checks between the CLI and project hosts.
package rvcregistry

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/strictjson"
)

type Settings struct {
	Python     string  `json:"python"`
	Project    string  `json:"project"`
	Separation string  `json:"separation_models,omitempty"`
	Profiles   []Voice `json:"profiles,omitempty"`
}
type Voice struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Index   string `json:"index,omitempty"`
	Speaker int    `json:"speaker_id"`
}

func FileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("资源无法读取")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return "", errors.New("资源须为非空文件")
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", errors.New("无法核对文件摘要")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (v Voice) Version() (string, error) {
	model, err := FileHash(v.Model)
	if err != nil {
		return "", fmt.Errorf("%s 模型无法读取", v.ID)
	}
	var index string
	if v.Index != "" {
		index, err = FileHash(v.Index)
		if err != nil {
			return "", fmt.Errorf("%s 索引无法读取", v.ID)
		}
	}
	return mediaspec.SpeechSHA256([]byte(fmt.Sprintf("%s:%s:%d", model, index, v.Speaker))), nil
}
func Load(path string) (Settings, []byte, error) {
	var c Settings
	b, err := os.ReadFile(path)
	if err != nil || strictjson.DecodeKnownFields(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &c) != nil || c.Python == "" || c.Project == "" {
		return c, nil, errors.New("请检查 RVC 配置和专用 Python 路径")
	}
	resolve := func(s string) string {
		if s == "" || filepath.IsAbs(s) {
			return s
		}
		return filepath.Join(filepath.Dir(path), s)
	}
	c.Python = resolve(c.Python)
	c.Project = resolve(c.Project)
	c.Separation = resolve(c.Separation)
	if st, err := os.Stat(c.Python); err != nil || !st.Mode().IsRegular() {
		return c, nil, errors.New("找不到专用 Python")
	}
	seen := map[string]bool{}
	pattern := regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	for i := range c.Profiles {
		v := &c.Profiles[i]
		if !pattern.MatchString(v.ID) || seen[v.ID] || v.Speaker < 0 || !strings.EqualFold(filepath.Ext(v.Model), ".pth") {
			return c, nil, errors.New("请检查声线 ID、模型和说话人编号")
		}
		if v.Index != "" && (!strings.EqualFold(filepath.Ext(v.Index), ".index") || strings.Contains(filepath.Base(v.Index), "trained")) {
			return c, nil, errors.New("请直接指定实际使用的 added 索引，避免引擎替换路径")
		}
		seen[v.ID] = true
		v.Model = resolve(v.Model)
		v.Index = resolve(v.Index)
	}
	return c, b, nil
}

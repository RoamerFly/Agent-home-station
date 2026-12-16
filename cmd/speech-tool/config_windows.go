package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/voiceregistry"
)

func register(config, out string) error {
	if !strings.EqualFold(filepath.Dir(config), filepath.Dir(out)) || !strings.EqualFold(filepath.Ext(out), ".json") {
		return errors.New("请在草稿同目录指定新的 JSON 文件")
	}
	r, _, err := voiceregistry.Load(config, true)
	if err != nil {
		return err
	}
	if err = r.Verify(config, true, ""); err != nil {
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

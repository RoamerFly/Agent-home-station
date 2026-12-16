//go:build workbench_wechat

package main

import (
	"io"
	"os"

	"wechat-bot/internal/workbench/wechatdesktop"
)

func init() {
	desktopApp = "wechat"
	openDesktop = func(id string, stdio bool, out io.Writer) error {
		var control io.Reader
		if stdio {
			control = os.Stdin
		}
		return wechatdesktop.Run(control, out)
	}
}

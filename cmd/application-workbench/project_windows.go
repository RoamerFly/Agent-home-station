package main

import (
	"context"
	"io"
	"os"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workbench/projectbridge"
)

type projectOptions struct{ input, state, approved, session string }

func (o projectOptions) invoke(id, directory string, catalog pluginhost.ToolCatalog, in io.Reader, out io.Writer) error {
	opts := projectbridge.Options{Input: o.input, State: o.state, Approved: o.approved, Session: o.session}
	return opts.Invoke(context.Background(), id, directory, catalog, in, out)
}

func desktopToolRoot() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return defaultToolRoot(exe)
}

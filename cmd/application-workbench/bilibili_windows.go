//go:build workbench_bilibili

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/workbench/bilibili"
)

func init() {
	bindApplication = func(id string, flags *flag.FlagSet) applicationAction {
		if id != "bilibili" {
			return nil
		}
		var a commentsAction
		flags.BoolVar(&a.active, "comments", false, "读取选定作品的离线评论")
		flags.StringVar(&a.query.Root, "root", "", "主评论编号，指定后按楼层原序查看回复")
		flags.StringVar(&a.query.Sort, "sort", "time", "主评论排序 hot 或 time")
		flags.IntVar(&a.query.Page, "page", 1, "页码，从 1 开始")
		flags.IntVar(&a.query.PageSize, "page-size", 20, "每页条数")
		return &a
	}
}

type commentsAction struct {
	active bool
	query  bilibili.Query
}

func (a *commentsAction) selected() bool { return a.active }

func (a *commentsAction) execute(input string, out io.Writer) error {
	if err := a.query.Validate(); err != nil {
		return err
	}
	if input == "" {
		return errors.New("请用 --input 指定离线评论文件")
	}
	file, err := localinput.Open(input)
	if err != nil {
		return errors.New("无法打开选定的普通文件")
	}
	defer file.Close()
	result, err := bilibili.ReadPage(file, a.query)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

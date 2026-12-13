package douyincoord

import "wechat-bot/internal/workbenchlink"

func New(base string) *Store { return &Store{base: base, protect: workbenchlink.Protect} }

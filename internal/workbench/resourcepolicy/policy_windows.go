// Package resourcepolicy intersects a session grant with the approved
// project operations. Calling adapters still verify the live package digest,
// caller identity and configuration immediately before execution and commit.
package resourcepolicy

import (
	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

type Grant struct {
	Rights                          projectbridge.Rights
	Directory                       string
	RVC                             rvcbridge.Approval
	Voice                           voicebridge.Approval
	Media                           mediabridge.Approval
	TTS, ASR                        asrbridge.Approval
	Document, DocumentOutput, Audio portablebridge.Approval
}

func (g Grant) Allows(op string) bool {
	read, write := g.Rights.Allows("server_read"), g.Rights.Allows("server_write")
	approved := func(a portablebridge.Approval) bool {
		return a.Descriptor != "" && a.Python != "" && projectbridge.SeparateDirectory(g.Directory, a.Directory)
	}
	switch op {
	case rvcbridge.Name:
		return read && write && g.RVC.Allowed(g.Directory)
	case voicebridge.Name:
		return write && g.Voice.Allowed(g.Directory)
	case mediabridge.Name:
		return read && g.Media.Allowed(g.Directory)
	case asrbridge.SpeechName:
		return write && g.TTS.PhonemizerHash != "" && g.TTS.Allowed(g.Directory)
	case asrbridge.Name:
		return read && g.ASR.Allowed(g.Directory)
	case documentbridge.OutputName:
		return read && write && approved(g.DocumentOutput)
	case audiobridge.Name:
		return read && write && approved(g.Audio)
	case documentbridge.Name:
		return read && approved(g.Document)
	}
	return false
}

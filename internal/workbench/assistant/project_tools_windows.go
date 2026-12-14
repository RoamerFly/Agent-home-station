package assistant

import (
	"slices"
	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

func (g projectGrant) rights() projectbridge.Rights {
	return projectbridge.Rights{ID: g.ID, Ops: g.Ops}
}
func (g projectGrant) allows(op string) bool {
	if op == rvcbridge.Name {
		return g.RVC.Allowed(g.Directory) && g.rights().Allows("server_read") && g.rights().Allows("server_write")
	}
	if op == voicebridge.Name {
		return g.Voice.Allowed(g.Directory) && g.rights().Allows("server_write")
	}
	if op == mediabridge.Name {
		return g.Media.Allowed(g.Directory) && g.rights().Allows("server_read")
	}
	if op == asrbridge.SpeechName {
		return g.TTS.PhonemizerHash != "" && g.TTS.Allowed(g.Directory) && g.rights().Allows("server_write")
	}
	if op == asrbridge.Name {
		return g.ASR.Allowed(g.Directory) && g.rights().Allows("server_read")
	}
	if op == documentbridge.OutputName {
		return g.DocumentOutput.Descriptor != "" && g.DocumentOutput.Python != "" && g.rights().Allows("server_read") && g.rights().Allows("server_write")
	}
	if op == audiobridge.Name {
		return g.Audio.Descriptor != "" && g.Audio.Python != "" && g.rights().Allows("server_read") && g.rights().Allows("server_write")
	}
	if op == documentbridge.Name {
		return g.ID != "" && g.Document.Descriptor != "" && g.Document.Python != "" && slices.Contains(g.Ops, "read")
	}
	return g.rights().Allows(op)
}
func (g projectGrant) tools() []mcptools.Tool {
	tools := g.rights().Tools()
	if g.allows(rvcbridge.Name) {
		tools = append(tools, rvcbridge.Tool(g.RVC))
	}
	if g.allows(voicebridge.Name) {
		if tool := voicebridge.Tool(g.Voice, g.Directory); tool.Name != "" {
			tools = append(tools, tool)
		}
	}
	if g.allows(mediabridge.Name) {
		tools = append(tools, mediabridge.Tool(g.Media))
	}
	if g.allows(asrbridge.SpeechName) {
		tools = append(tools, asrbridge.SpeechTool())
	}
	if g.allows(asrbridge.Name) {
		tools = append(tools, asrbridge.Tool())
	}
	if g.allows(documentbridge.Name) {
		tools = append(tools, documentbridge.Tool(g.Document.PDF, g.Document.OCR))
	}
	if g.allows(documentbridge.OutputName) {
		tools = append(tools, documentbridge.OutputTool(g.DocumentOutput.PDF, g.DocumentOutput.OCR))
	}
	if g.allows(audiobridge.Name) {
		tools = append(tools, audiobridge.Tool())
	}
	return tools
}

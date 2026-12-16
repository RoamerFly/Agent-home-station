package assistant

import (
	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workbench/resourcepolicy"
)

func (g projectGrant) rights() projectbridge.Rights {
	return projectbridge.Rights{ID: g.ID, Ops: g.Ops}
}
func (g projectGrant) resources() resourcepolicy.Grant {
	return resourcepolicy.Grant{Rights: g.rights(), Directory: g.Directory, RVC: g.RVC, Voice: g.Voice, Media: g.Media, TTS: g.TTS, ASR: g.ASR, Document: g.Document, DocumentOutput: g.DocumentOutput, Audio: g.Audio}
}
func (g projectGrant) allows(op string) bool {
	return g.rights().Allows(op) || g.resources().Allows(op)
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

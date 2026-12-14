package assistant

import (
	"slices"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/workbench/projectbridge"
)

func (g projectGrant) rights() projectbridge.Rights {
	return projectbridge.Rights{ID: g.ID, Ops: g.Ops}
}
func (g projectGrant) allows(op string) bool {
	if op == documentbridge.Name {
		return g.ID != "" && g.Document.Descriptor != "" && g.Document.Python != "" && slices.Contains(g.Ops, "read")
	}
	return g.rights().Allows(op)
}
func (g projectGrant) tools() []mcptools.Tool {
	tools := g.rights().Tools()
	if g.allows(documentbridge.Name) {
		tools = append(tools, documentbridge.Tool(g.Document.PDF, g.Document.OCR))
	}
	return tools
}

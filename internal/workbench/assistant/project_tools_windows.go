package assistant

import (
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/workbench/projectbridge"
)

func (g projectGrant) rights() projectbridge.Rights {
	return projectbridge.Rights{ID: g.ID, Ops: g.Ops}
}
func (g projectGrant) allows(op string) bool  { return g.rights().Allows(op) }
func (g projectGrant) tools() []mcptools.Tool { return g.rights().Tools() }

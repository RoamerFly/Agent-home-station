package documentbridge

import (
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
)

const Name = "project_workspace_document"

var ErrAccess = portablebridge.ErrAccess

type Approval = portablebridge.Approval
type Package portablebridge.Package

func Discover(directory string, catalog pluginhost.ToolCatalog) (Approval, Package) {
	a, p := portablebridge.Discover(directory, "document-workshop", ">=0.1.16 <0.2.0", catalog)
	return a, Package(p)
}

func Runtime(directory string) (string, map[string]string) { return portablebridge.Runtime(directory) }

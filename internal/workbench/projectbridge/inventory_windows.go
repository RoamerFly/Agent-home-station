package projectbridge

import (
	"errors"
	"os"

	"wechat-bot/internal/pluginhost"
)

// Inventory is local settings information, never an execution grant. Keep
// registered external paths, host routes and package configuration private.
type Inventory struct {
	Root   string     `json:"root"`
	Tools  []ToolInfo `json:"tools"`
	Issues []string   `json:"issues"`
}

type ToolInfo struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	Directory string `json:"directory"`
	Use       string `json:"use"`
	Resources string `json:"resources,omitempty"`
}

func InspectTools(root string, wechat bool) (Inventory, error) {
	out := Inventory{Root: root, Tools: []ToolInfo{}, Issues: []string{}}
	catalog, err := pluginhost.DiscoverTools(root)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Lstat(root); errors.Is(e, os.ErrNotExist) {
			return out, nil
		}
	}
	if err != nil {
		return Inventory{}, errors.New("无法读取 publictools，请检查目录位置、访问权限和链接")
	}
	for _, t := range catalog.Tools {
		usage := toolUse(t.ID, wechat)
		if t.Status != "ready" {
			usage = "包未就绪，请检查版本和安装文件"
		}
		dir := t.Directory
		if t.External {
			dir = "已登记的外部目录"
		}
		var resources string
		if t.Status == "ready" {
			resources = map[string]string{
				"rvc":                 "按项目选择换声和分离模型",
				"station-speech":      "仅可使用本次授权的已登记声线",
				"audio-cpp":           "转写和合成分别授权，模型目录保持私有",
				"comfyui":             "仅可调用已授权工作流，安装包不授予自定义节点目录权限",
				"project-development": "只开放选定项目内的相对路径，分段任务按原授权续办",
			}[t.ID]
		}
		out.Tools = append(out.Tools, ToolInfo{Resources: resources, ID: t.ID, Version: t.Version, Directory: dir, Use: usage})
	}
	for _, issue := range catalog.Issues {
		out.Issues = append(out.Issues, explainIssue(issue))
	}
	return out, nil
}

func toolUse(id string, wechat bool) string {
	prefix := "聊天"
	if wechat {
		prefix = "可信私聊"
	}
	switch id {
	case "obs-preview":
		if wechat {
			return "独立打开节目预览"
		}
		return "在设置中打开 OBS 节目预览"
	case "web-search":
		return prefix + " · 公开联网搜索"
	case "share-reader":
		return prefix + " · 读取分享链接"
	case "external-tools":
		return prefix + " · 连接外部工具"
	case "comfyui":
		return prefix + " · 本机工作流"
	case "yue":
		return prefix + " · 通过 ComfyUI 作曲"
	}
	project := map[string]string{
		"project-development": "项目文件管理", "audio-workshop": "音频剪辑", "document-workshop": "文档查读与另存",
		"media-understanding": "媒体理解", "rvc": "变声", "audio-cpp": "语音转写与合成", "station-speech": "登记声线合成",
	}
	if name := project[id]; name != "" {
		return prefix + " · 项目授权 · " + name
	}
	return "已识别，请核对工作台是否支持此工具"
}

func explainIssue(i pluginhost.CatalogIssue) string {
	label := i.Directory
	if i.ID != "" && i.ID != i.Directory {
		label += "（" + i.ID + "）"
	}
	reason := "请检查清单和包内文件，必要时重新解压完整工具包"
	switch i.Code {
	case "disabled":
		reason = "已停用"
	case "duplicate_id":
		reason = "工具重复，请只保留一份并检查外部登记"
	case "inaccessible_or_linked", "unreadable_directory":
		reason = "目录不可读或为链接"
	case "external_changed", "external_unavailable":
		reason = "外部工具已变化或无法访问，请重新登记"
	case "unsupported_platform":
		reason = "请选择 Windows 版本"
	case "invalid_entrypoint", "invalid_standalone":
		reason = "缺少可用入口，请核对解压层级和程序文件"
	case "package_python_missing", "invalid_python_manifest", "incomplete_python_runtime", "invalid_python_runtime":
		reason = "包内运行环境不完整，请重新解压"
	case "dependency_missing", "dependency_incompatible", "dependency_cycle", "dependency_unavailable":
		reason = map[string]string{"dependency_missing": "缺少依赖", "dependency_incompatible": "依赖版本不符", "dependency_cycle": "循环依赖", "dependency_unavailable": "依赖不可用"}[i.Code] + " " + i.Dependency + " " + i.Required
		if i.Installed != "" {
			reason += "（已装 " + i.Installed + "）"
		}
		if i.Optional {
			reason = "可选功能 · " + reason
		}
	}
	return label + " · " + reason
}

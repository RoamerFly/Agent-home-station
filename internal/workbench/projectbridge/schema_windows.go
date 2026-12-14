package projectbridge

import (
	"encoding/json"

	"wechat-bot/internal/mcptools"
)

type Rights struct {
	ID  string
	Ops []string
}

func Operation(right string) string {
	switch right {
	case "list", "read", "search", "mkdir", "edit":
		return "server_" + right
	case "create":
		return "server_write"
	case "copy_file":
		return "server_copy"
	case "rename_file":
		return "server_rename"
	case "move_file":
		return "server_move"
	case "delete_file":
		return "server_delete"
	case "restore_file":
		return "server_restore"
	}
	return ""
}
func IsWrite(op string) bool {
	switch op {
	case "server_write", "server_mkdir", "server_edit", "server_delete", "server_restore", "server_copy", "server_rename", "server_move":
		return true
	}
	return false
}
func (g Rights) Allows(op string) bool {
	if g.ID == "" || op == "" {
		return false
	}
	if op == "server_status" {
		return true
	}
	for _, right := range g.Ops {
		if Operation(right) == op {
			return true
		}
	}
	return false
}

func (g Rights) Tools() []mcptools.Tool {
	if g.ID == "" {
		return nil
	}
	tools := []mcptools.Tool{}
	add := func(name, description, props string, required ...string) {
		if !g.Allows(name) {
			return
		}
		schema := `{"type":"object","properties":{` + props + `},"additionalProperties":false`
		if len(required) > 0 {
			b, _ := json.Marshal(required)
			schema += `,"required":` + string(b)
		}
		tools = append(tools, mcptools.Tool{Name: name, Description: description, InputSchema: json.RawMessage(schema + "}")})
	}
	const path = `"path":{"type":"string","description":"授权项目内相对路径，用 / 分隔，根目录为 ."}`
	const page = `"cursor":{"type":"string"},"limit":{"type":"integer","minimum":1}`
	const encoding = `"encoding":{"type":"string","enum":["utf8","base64"]}`
	const content = `"content":{"type":"string"},` + encoding
	const offsets = `"offset":{"type":"integer","minimum":0},"length":{"type":"integer","minimum":0}`
	const expected = `"expected_sha256":{"type":"string","description":"完整文件 file_sha256，不能用 page_sha256"}`
	add("server_status", "列出本会话项目编号与实际权限。", page)
	add("server_list", "分页列出项目目录内容。", path+","+page)
	add("server_search", "递归搜索文件名或内容，内容搜索还要有读取权限。", path+","+page+","+content+`,"mode":{"type":"string","enum":["name","content"]},"exclude_dirs":{"type":"array","items":{"type":"string"}},"page_bytes":{"type":"integer","minimum":0},"max_files":{"type":"integer","minimum":0}`, "content")
	add("server_read", "按字节读取项目文件，编辑或回收前传 include_sha256=true。", path+","+offsets+","+encoding+`,"page_bytes":{"type":"integer","minimum":1},"include_sha256":{"type":"boolean"},"resource_version":{"type":"string"}`, "path")
	add("server_mkdir", "新建项目子目录。", path+`,"parents":{"type":"boolean"}`, "path")
	add("server_write", "新建文件，已有文件不会被覆盖。", path+","+content, "path", "content")
	add("server_edit", "按文件摘要编辑。默认替换全文，offset 和 length 按字节指定替换范围。", path+","+content+","+expected+","+offsets, "path", "content", "expected_sha256")
	const origin = `"source":{"type":"string"},"resource_version":{"type":"string","description":"server_read 返回的源文件版本"}`
	for _, item := range [][2]string{{"server_copy", "复制文件"}, {"server_rename", "同目录内改名"}, {"server_move", "移到另一个目录"}} {
		add(item[0], item[1]+"。先用 server_read 获取 source 完整摘要和版本。path 是尚不存在的目标文件相对路径。", path+","+expected+","+origin, "source", "path", "expected_sha256", "resource_version")
	}
	add("server_delete", "仅回收普通文件，保留可恢复副本。记录回执中的 restore_id。", path+","+expected, "path", "expected_sha256")
	add("server_restore", "使用回收回执，在原路径恢复普通文件。", path+","+expected+`,"restore_id":{"type":"string"}`, "path", "expected_sha256", "restore_id")
	return tools
}

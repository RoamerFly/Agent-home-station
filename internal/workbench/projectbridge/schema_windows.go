package projectbridge

import (
	"encoding/json"
	"slices"
	"strings"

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
	case "copy_file", "copy_directory":
		return "server_copy"
	case "rename_file", "rename_directory":
		return "server_rename"
	case "move_file", "move_directory":
		return "server_move"
	case "delete_file", "delete_directory":
		return "server_delete"
	case "restore_file", "restore_directory":
		return "server_restore"
	}
	return ""
}
func IsWrite(op string) bool {
	switch op {
	case "server_upload_step", "server_copy_step", "server_write", "server_mkdir", "server_edit", "server_delete", "server_restore", "server_copy", "server_rename", "server_move":
		return true
	}
	return false
}
func (g Rights) Allows(op string) bool {
	if g.ID == "" || op == "" {
		return false
	}
	switch op {
	case "server_status":
		return true
	case "server_staged_tasks":
		return g.Allows("server_copy") || g.Allows("server_upload_step")
	case "server_upload_step":
		return g.Allows("server_write") || g.Allows("server_edit")
	case "server_copy_step":
		return g.Allows("server_copy")
	case "server_copy_preview":
		return g.directory("server_copy") || g.directory("server_move") || g.directory("server_rename")
	case "server_delete_preview":
		return g.directory("server_delete")
	}
	for _, right := range g.Ops {
		if Operation(right) == op {
			return true
		}
	}
	return false
}

func (g Rights) directory(op string) bool {
	return slices.Contains(g.Ops, strings.TrimPrefix(op, "server_")+"_directory")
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
	add("server_staged_tasks", "列出当前项目授权的分段任务和工具入口。重启后先按任务编号核对，未确认时不要自动重试。按 cursor 和 limit 续查。", page)
	add("server_status", "列出本会话项目编号与实际权限。", page)
	add("server_list", "分页列出项目目录内容。", path+","+page)
	add("server_search", "递归搜索文件名或内容，内容搜索还要有读取权限。", path+","+page+","+content+`,"mode":{"type":"string","enum":["name","content"]},"exclude_dirs":{"type":"array","items":{"type":"string"}},"page_bytes":{"type":"integer","minimum":0},"max_files":{"type":"integer","minimum":0}`, "content")
	add("server_read", "按字节读取项目文件，编辑或回收前传 include_sha256=true。", path+","+offsets+","+encoding+`,"page_bytes":{"type":"integer","minimum":1},"include_sha256":{"type":"boolean"},"resource_version":{"type":"string"}`, "path")
	add("server_mkdir", "新建项目子目录。", path+`,"parents":{"type":"boolean"}`, "path")
	const chunk = `,"total_bytes":{"type":"integer","minimum":1},"payload_sha256":{"type":"string","pattern":"^[a-fA-F0-9]{64}$"}`
	const hint = "分段时首段同时提供替换内容的总字节 total_bytes 和完整 payload_sha256，不可猜测摘要。partial 仅暂存，用 server_upload_step 续办。"
	add("server_upload_step", "用最新 partial 的 task_id 续写下一段（append 需 content）、核对（probe）或按用户要求取消暂存（abort）。核对与取消不传内容。仅 completed 表示已写入。", `"task_id":{"type":"string"},"action":{"type":"string","enum":["append","probe","abort"]},`+content, "task_id", "action")
	add("server_write", "新建文件，已有文件不会被覆盖。"+hint, path+","+content+chunk, "path", "content")
	add("server_edit", "按文件摘要编辑。默认替换全文，offset 和 length 按字节指定替换范围。"+hint, path+","+content+","+expected+","+offsets+chunk, "path", "content", "expected_sha256")
	const digest = `"expected_sha256":{"type":"string","description":"文件的 file_sha256 或目录预览的 expected_sha256"}`
	const origin = `"source":{"type":"string"},"resource_version":{"type":"string"}`
	recursive := `"recursive":{"type":"boolean","enum":[false]}`
	scope := "仅限空目录。"
	if slices.Contains(g.Ops, "recursive") {
		recursive = `"recursive":{"type":"boolean"}`
		scope = "非空目录须明确传 recursive=true。"
	}
	preview := path + "," + recursive + "," + page
	add("server_copy_preview", "预览复制、移动或改名的源目录。"+scope+"用 limit 和 cursor 分页核对完整 manifest。", preview, "path", "recursive")
	add("server_delete_preview", "只读预览待回收目录。"+scope+"用 limit 和 cursor 分页核对完整 manifest。", preview, "path", "recursive")
	for _, item := range [][2]string{{"server_copy", "复制"}, {"server_rename", "同目录改名"}, {"server_move", "移动到另一目录"}, {"server_delete", "回收并保留恢复副本"}, {"server_restore", "按回收回执原位恢复"}} {
		op := item[0]
		if !g.Allows(op) {
			continue
		}
		props := path + "," + digest
		required := []string{"path", "expected_sha256"}
		transfer := op != "server_delete" && op != "server_restore"
		desc := item[1] + "。"
		if transfer {
			props += "," + origin
			required = append(required, "source", "resource_version")
			desc += "path 是尚不存在的目标相对路径。"
		}
		if op == "server_restore" {
			props += `,"restore_id":{"type":"string"}`
			required = append(required, "restore_id")
			desc += "沿用原回收任务的 path、expected_sha256 和 restore_id。"
		}
		if op == "server_delete" {
			desc += "记录回收回执和任务编号以便恢复。"
		}
		file := slices.Contains(g.Ops, strings.TrimPrefix(op, "server_")+"_file")
		if file {
			if op == "server_restore" {
				desc += "恢复文件时省略 directory。"
			} else {
				desc += "文件先用 server_read 取完整摘要和版本，省略 directory。"
			}
		}
		if g.directory(op) {
			props += `,"directory":{"type":"object","properties":{` + recursive + `,"entries":{"type":"integer","minimum":1}},"required":["recursive","entries"],"additionalProperties":false}`
			if !file {
				required = append(required, "directory")
				desc += "仅允许目录。"
			}
			switch op {
			case "server_delete":
				desc += "目录先用 server_delete_preview 逐页核对，沿用 path、directory、expected_sha256。"
			case "server_restore":
				desc += "目录须沿用原回收时的 directory。"
			default:
				desc += "目录先用 server_copy_preview 逐页核对，沿用 source、directory、expected_sha256、resource_version。"
			}
			desc += scope
		}
		if op == "server_copy" {
			pages := ""
			if file {
				pages += `,"page_bytes":{"type":"integer","minimum":1}`
				props += `,"total_bytes":{"type":"integer","minimum":0}` + pages
				desc += "大文件可同时指定 total_bytes 和 page_bytes 按字节分段。"
			}
			if g.directory(op) {
				entries := `,"page_entries":{"type":"integer","minimum":1}`
				pages += entries
				props += entries
				desc += "目录可指定 page_entries 分批复制。"
			}
			desc += "partial 仅表示暂存，记录 task_id，用 server_copy_step 续办。"
			add("server_copy_step", "按原复制回执查询暂存进度、继续或按用户要求放弃暂存。仅用原 partial 的 task_id，查询后仍用原编号，继续后用最新 partial 编号。仅继续时可调整对应批量。", `"task_id":{"type":"string"},"action":{"type":"string","enum":["probe_copy","continue_copy","abort_copy"]}`+pages, "task_id", "action")
		}
		add(op, desc, props, required...)
	}
	return tools
}

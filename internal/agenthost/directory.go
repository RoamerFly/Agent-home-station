package agenthost

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// Directory describes a root or a named subdirectory of an already granted
// root. An ID or cursor never grants access. Callers rebuild the authorized
// list from trusted state before every page and recheck before file I/O.
type Directory struct {
	ID               string   `json:"id"`
	Parent           string   `json:"parent_id,omitempty"`
	Path             string   `json:"path"`
	Source           string   `json:"source"`
	Operations       []string `json:"operations"`
	PluginID         string   `json:"plugin_id,omitempty"`
	AppID            string   `json:"app_id,omitempty"`
	EntryPoint       string   `json:"entrypoint,omitempty"`
	CapabilitiesFile string   `json:"capabilities_file,omitempty"`
	Version          string   `json:"version,omitempty"`
	Digest           string   `json:"package_digest,omitempty"`
}

type DirectoryQuery struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}

type DirectoryPage struct {
	Version     string      `json:"authorization_version"`
	Directories []Directory `json:"directories"`
	Offset      int         `json:"offset"`
	Limit       int         `json:"limit"`
	Total       int         `json:"total"`
	Next        string      `json:"next_cursor,omitempty"`
}

// Scope includes caller identity and grant revisions, never returned verbatim.
// Changes to a path, effective permissions or order also invalidate cursors.
func PageDirectories(scope string, dirs []Directory, query DirectoryQuery) (DirectoryPage, error) {
	limit := 32
	if query.Limit != nil {
		limit = *query.Limit
	}
	if limit < 1 || scope == "" {
		return DirectoryPage{}, errors.New("目录查询需要有效授权，limit 须为正整数")
	}
	if dirs == nil {
		dirs = []Directory{}
	}
	data, err := json.Marshal([]any{"workspace-directories-v1", scope, dirs})
	if err != nil {
		return DirectoryPage{}, err
	}
	hash := sha256.Sum256(data)
	version := hex.EncodeToString(hash[:])
	offset := 0
	if query.Cursor != "" {
		prefix, pos, ok := strings.Cut(query.Cursor, ":")
		offset, err = strconv.Atoi(pos)
		if !ok || err != nil || prefix != version || offset <= 0 || offset >= len(dirs) || strconv.Itoa(offset) != pos {
			return DirectoryPage{}, errors.New("目录授权、范围或续页位置已变化，请从第一页重新查询")
		}
	}
	end := offset + min(len(dirs)-offset, limit)
	page := DirectoryPage{Version: version, Directories: dirs[offset:end], Offset: offset, Limit: limit, Total: len(dirs)}
	if end < len(dirs) {
		page.Next = version + ":" + strconv.Itoa(end)
	}
	return page, nil
}

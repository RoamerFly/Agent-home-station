// Package publicbridge runs separately approved anonymous readers without
// project, account or model credentials.
package publicbridge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const Web = "public_web"
const Share = "public_share"

var ErrAccess = errors.New("公开读取工具或授权已变化，请重新核对联网权限")

type Readers struct {
	Web   portablebridge.Approval `json:"web"`
	Share portablebridge.Approval `json:"share"`
}

func Discover(dir string) (Readers, error) {
	catalog, err := pluginhost.DiscoverTools(dir)
	if err != nil {
		return Readers{}, ErrAccess
	}
	web, _ := reader(dir, catalog, Web)
	share, _ := reader(dir, catalog, Share)
	return Readers{web, share}, nil
}
func reader(dir string, catalog pluginhost.ToolCatalog, name string) (portablebridge.Approval, portablebridge.Package) {
	id, versions := "web-search", ">=0.3.9 <0.4.0"
	if name == Share {
		id, versions = "share-reader", ">=0.1.14 <0.2.0"
	}
	a, p := portablebridge.Discover(dir, id, versions, catalog)
	if p.Files["runtime/ReadPublic.exe"] == "" || !slices.ContainsFunc(catalog.Tools, func(t pluginhost.CatalogTool) bool { return t.ID == id && slices.Contains(t.Permissions, "network") }) {
		return portablebridge.Approval{}, portablebridge.Package{}
	}
	return a, p
}
func (r Readers) Matches(current Readers) bool {
	empty := portablebridge.Approval{}
	return (r.Web.Descriptor != "" || r.Share.Descriptor != "") && (r.Web == empty || r.Web == current.Web) && (r.Share == empty || r.Share == current.Share)
}

func (r Readers) Tools() []mcptools.Tool {
	var tools []mcptools.Tool
	common := `"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1},"max_bytes":{"type":"integer","minimum":1,"maximum":4194304},"timeout_seconds":{"type":"integer","minimum":1},"expected_sha256":{"type":"string","pattern":"^[a-fA-F0-9]{64}$"}`
	if r.Web.Descriptor != "" {
		tools = append(tools, mcptools.NewTool(Web, "仅在用户要求查找公开资料时联网。需登录或验证时请用户自行打开原链接，不索取授权或凭据。search 传 query、可选 count 和 source=bilibili 或 alibaba，research 传 research 对象，mode 可选 web/news/papers/patents/policy/docs/business/media/research/images/products/page，支持 query、queries、urls、site、reference_url、render、candidate_limit、scan_offset、limit、offset。read 传 url 读取网页，discover 传 url 读 RSS/Atom。可用 offset、limit 续查，read 续读可传 expected_sha256。max_bytes 和 timeout_seconds 仅适用于 search、read。不得发送私人数据。", `{"type":"object","additionalProperties":false,"required":["operation"],"properties":{"operation":{"enum":["search","read","discover","research"],"type":"string"},"research":{"type":"object"},"query":{"type":"string"},"url":{"type":"string"},"count":{"type":"integer","minimum":1},"source":{"type":"string","enum":["bilibili","alibaba"]},`+common+`}}`))
	}
	if r.Share.Descriptor != "" {
		tools = append(tools, mcptools.NewTool(Share, "只解析用户指定的公开分享链接，不携带平台登录。正文与媒体候选分别用 offset、limit 和 candidate_offset、candidate_limit 续读，核对 expected_sha256。video_required 表示需要视频。视频号须由微信工作台处理。", `{"type":"object","additionalProperties":false,"required":["url"],"properties":{"url":{"type":"string"},"candidate_offset":{"type":"integer","minimum":0},"candidate_limit":{"type":"integer","minimum":1},"video_required":{"type":"boolean"},`+common+`}}`))
	}
	return tools
}

type request struct {
	Research    json.RawMessage `json:"research"`
	Operation   string          `json:"operation"`
	Query       string          `json:"query"`
	URL         string          `json:"url"`
	Source      string          `json:"source"`
	Count       *int            `json:"count"`
	Offset      *int            `json:"offset"`
	Limit       *int            `json:"limit"`
	Max         *int            `json:"max_bytes"`
	Timeout     *int            `json:"timeout_seconds"`
	Digest      string          `json:"expected_sha256"`
	MediaOffset *int            `json:"candidate_offset"`
	MediaLimit  *int            `json:"candidate_limit"`
	Video       *bool           `json:"video_required"`
}

func arguments(name string, raw json.RawMessage) ([]string, error) {
	var q request
	if tooltask.Decode(raw, &q) != nil {
		return nil, tooltask.ErrInvalid
	}
	if len(q.Research) > 0 || q.Operation == "research" {
		var envelope map[string]json.RawMessage
		if json.Unmarshal(raw, &envelope) != nil || len(envelope) != 2 || name != Web || q.Operation != "research" || len(q.Research) == 0 || q.Research[0] != '{' {
			return nil, tooltask.ErrInvalid
		}
		return []string{"research", string(q.Research)}, nil
	}
	if name == Share {
		if q.Operation != "" {
			return nil, tooltask.ErrInvalid
		}
		q.Operation = "resolve"
	} else if name != Web || q.Operation == "resolve" || q.MediaOffset != nil || q.MediaLimit != nil || q.Video != nil {
		return nil, tooltask.ErrInvalid
	}
	operand := q.URL
	args := []string{q.Operation}
	if q.Operation == "search" {
		if q.URL != "" || q.Digest != "" || strings.TrimSpace(q.Query) == "" || q.Source != "" && q.Source != "bilibili" && q.Source != "alibaba" {
			return nil, tooltask.ErrInvalid
		}
		operand = q.Query
		if q.Source != "" {
			args = append(args, "--source", q.Source)
		}
	} else {
		if q.Query != "" || q.Source != "" || q.Count != nil {
			return nil, tooltask.ErrInvalid
		}
		u, err := url.Parse(q.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
			return nil, tooltask.ErrInvalid
		}
		switch q.Operation {
		case "discover":
			if q.Max != nil || q.Timeout != nil || q.Digest != "" {
				return nil, tooltask.ErrInvalid
			}
		case "read", "resolve":
			if q.Digest != "" {
				if b, e := hex.DecodeString(q.Digest); e != nil || len(b) != 32 {
					return nil, tooltask.ErrInvalid
				}
				args = append(args, "--expected-sha256", strings.ToLower(q.Digest))
			}
		default:
			return nil, tooltask.ErrInvalid
		}
	}
	if strings.ContainsRune(operand, 0) || q.Max != nil && *q.Max > 4<<20 {
		return nil, tooltask.ErrInvalid
	}
	if q.Video != nil && *q.Video {
		args = append(args, "--video-required")
	}
	for _, opt := range []struct {
		flag  string
		value *int
		min   int
	}{
		{"--offset", q.Offset, 0}, {"--limit", q.Limit, 1}, {"--count", q.Count, 1}, {"--max-bytes", q.Max, 1}, {"--timeout-seconds", q.Timeout, 1}, {"--candidate-offset", q.MediaOffset, 0}, {"--candidate-limit", q.MediaLimit, 1},
	} {
		if opt.value != nil {
			if *opt.value < opt.min {
				return nil, tooltask.ErrInvalid
			}
			args = append(args, opt.flag, strconv.Itoa(*opt.value))
		}
	}
	return append(args, "--", operand), nil
}

func (r Readers) Invoke(ctx context.Context, dir, name string, raw json.RawMessage, check, watch func(context.Context) error) (string, error) {
	approved := r.Web
	if name == Share {
		approved = r.Share
	}
	if approved.Descriptor == "" {
		return "", ErrAccess
	}
	args, err := arguments(name, raw)
	if err != nil {
		return "", err
	}
	catalog, err := pluginhost.DiscoverTools(dir)
	if err != nil {
		return "", ErrAccess
	}
	a, p := reader(dir, catalog, name)
	if a != approved {
		return "", ErrAccess
	}
	data, runErr, err := p.ExecutePublic(ctx, a.Python, args, check, watch)
	if err != nil {
		return "", ErrAccess
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &response) != nil || response.OK && runErr != nil || !response.OK && response.Error == "" {
		return "", errors.New("公开读取未返回有效结果，请核对工具安装及请求参数")
	}
	return string(data), nil
}

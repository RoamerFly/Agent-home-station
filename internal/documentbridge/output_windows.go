package documentbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const OutputName = "project_workspace_document_output"

func OutputTool(pdf, ocr bool) mcptools.Tool {
	ops := `"create","revise-title"`
	desc := "在已授权项目另存新文件，不覆盖。path 与 output 都用项目相对路径和正斜线。create 将 UTF-8 TXT 或工坊版式 JSON 生成 DOCX，可设 title，提供标题时可指定 title_size_pt。revise-title 仅修改工坊 DOCX 的主标题字号，须指定 title_size_pt。"
	more := ""
	if pdf {
		ops += `,"export-pdf","extract-text"`
		desc += " export-pdf 从 DOCX 导出 PDF。extract-text 按 start_page、page_limit 从 PDF 提取文字到 TXT。"
		more += `,"start_page":{"type":"integer","minimum":1},"page_limit":{"type":"integer","minimum":1}`
	}
	if ocr {
		ops += `,"ocr"`
		desc += " ocr 从图片或扫描 PDF 识别文字到 TXT，可设语言、PDF 的选页与 dpi、psm、每页每步 timeout 秒。识别文字和导出排版需人工核对。"
		more += `,"language":{"type":"string","enum":["chi_sim+eng","eng+chi_sim","chi_sim","eng"]},"dpi":{"type":"integer","minimum":96,"maximum":300},"psm":{"type":"integer","enum":[3,4,5,6,7,8,9,10,11,13]},"timeout":{"type":"number","exclusiveMinimum":0}`
	}
	return mcptools.NewTool(OutputName, desc, `{"type":"object","additionalProperties":false,"required":["operation","path","output"],"properties":{"operation":{"type":"string","enum":[`+ops+`]},"path":{"type":"string"},"output":{"type":"string"},"resource_version":{"type":"string"},"title":{"type":"string","maxLength":256},"title_size_pt":{"type":"number","minimum":8,"maximum":48,"multipleOf":0.5}`+more+`}}`)
}

type documentOutput struct {
	Operation string   `json:"operation"`
	Path      string   `json:"path"`
	Output    string   `json:"output"`
	Resource  string   `json:"resource_version,omitempty"`
	Title     string   `json:"title,omitempty"`
	Size      *float64 `json:"title_size_pt,omitempty"`
	Page      *int     `json:"start_page,omitempty"`
	Count     *int     `json:"page_limit,omitempty"`
	Language  string   `json:"language,omitempty"`
	DPI       *int     `json:"dpi,omitempty"`
	PSM       *int     `json:"psm,omitempty"`
	Timeout   *float64 `json:"timeout,omitempty"`
}

func (d documentOutput) arguments(p Package, ext, out, input, tmp string) ([]string, error) {
	if d.Operation != "ocr" && (d.DPI != nil || d.PSM != nil || d.Timeout != nil || d.Language != "") ||
		d.Operation != "create" && d.Title != "" || d.Size != nil && (d.Operation != "create" && d.Operation != "revise-title" || *d.Size < 8 || *d.Size > 48 || math.Trunc(*d.Size*2) != *d.Size*2) ||
		(d.Page != nil || d.Count != nil) && ext != ".pdf" || d.Page != nil && *d.Page < 1 || d.Count != nil && *d.Count < 1 {
		return nil, tooltask.ErrInvalid
	}
	args := []string{d.Operation, "--input", input}
	switch d.Operation {
	case "create":
		if ext != ".txt" && ext != ".json" || out != ".docx" || d.Size != nil && strings.TrimSpace(d.Title) == "" || utf8.RuneCountInString(d.Title) > 256 || strings.ContainsRune(d.Title, 0) {
			return nil, tooltask.ErrInvalid
		}
		if d.Title != "" {
			args = append(args, "--title="+d.Title)
		}
	case "revise-title":
		if ext != ".docx" || out != ".docx" || d.Size == nil {
			return nil, tooltask.ErrInvalid
		}
	case "export-pdf":
		if ext != ".docx" || out != ".pdf" || p.Files["runtime/pdf/modules.zip"] == "" {
			return nil, tooltask.ErrInvalid
		}
	case "extract-text":
		if ext != ".pdf" || out != ".txt" || p.Files["runtime/pdf/modules.zip"] == "" {
			return nil, tooltask.ErrInvalid
		}
		if d.Page != nil {
			args = append(args, "--start-page", strconv.Itoa(*d.Page))
		}
		if d.Count != nil {
			args = append(args, "--page-limit", strconv.Itoa(*d.Count))
		}
	case "ocr":
		if out != ".txt" {
			return nil, tooltask.ErrInvalid
		}
		read := documentRead{Operation: "ocr", Page: d.Page, Count: d.Count, Language: d.Language, DPI: d.DPI, PSM: d.PSM, Timeout: d.Timeout}
		var err error
		args, err = read.arguments(p, ext, input)
		if err != nil {
			return nil, err
		}
	default:
		return nil, tooltask.ErrInvalid
	}
	if d.Size != nil {
		args = append(args, "--size", strconv.FormatFloat(*d.Size, 'g', -1, 64))
	}
	return append(args, "--output", filepath.Join(tmp, "result"+out)), nil
}

type documentRange struct {
	Start int   `json:"start_page,omitempty"`
	End   int   `json:"end_page,omitempty"`
	Total int   `json:"page_count,omitempty"`
	Next  *int  `json:"next_page,omitempty"`
	Empty []int `json:"pages_without_text,omitempty"`
}
type documentProof struct {
	documentRange
	OK         bool   `json:"ok"`
	Format     string `json:"format"`
	Digest     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	Characters int    `json:"text_characters"`
}

func (p Package) Output(ctx context.Context, in portablebridge.Input, raw json.RawMessage, save portablebridge.Save) (string, error) {
	var d documentOutput
	if tooltask.Decode(raw, &d) != nil || save == nil || strings.EqualFold(d.Path, d.Output) {
		return "", tooltask.ErrInvalid
	}
	for _, path := range []string{d.Path, d.Output} {
		if !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:") {
			return "", tooltask.ErrInvalid
		}
	}
	ext, out := strings.ToLower(filepath.Ext(d.Path)), strings.ToLower(filepath.Ext(d.Output))
	in.Path, in.Resource, in.MaxBytes = d.Path, d.Resource, 128<<20
	args := func(input, tmp string) ([]string, error) { return d.arguments(p, ext, out, input, tmp) }
	return portablebridge.Package(p).Execute(ctx, in, args, func(stdout []byte, runErr error, digest, revision, tmp string) (string, error) {
		var r struct {
			OK       bool   `json:"ok"`
			Input    string `json:"input_sha256"`
			Partial  bool   `json:"partial"`
			Evidence struct {
				documentRange
				Input string `json:"input_sha256"`
			} `json:"evidence"`
			Proof     documentProof `json:"verification"`
			TitleSize *float64      `json:"title_font_size_pt"`
		}
		if json.Unmarshal(stdout, &r) != nil {
			return "", errors.New("文档工坊未返回有效回执")
		}
		if d.Operation == "ocr" && r.Partial && r.Evidence.Input == digest {
			b, e := json.Marshal(map[string]any{"state": "partial", "saved": false, "range": r.Evidence.documentRange, "resource_version": revision, "message": "识别中断，未保存文件。可分段指定页码另存。"})
			return string(b), e
		}
		if runErr != nil || !r.OK || !r.Proof.OK || r.Input != digest || "."+r.Proof.Format != out {
			return "", errors.New("未生成成品，请核对文档格式、字号、页码或识别参数")
		}
		if d.Size != nil && (r.TitleSize == nil || *r.TitleSize != *d.Size) {
			return "", tooltask.ErrChanged
		}
		if d.Operation == "ocr" {
			if r.Evidence.Input != digest {
				return "", tooltask.ErrChanged
			}
			r.Proof.documentRange = r.Evidence.documentRange
		}
		task, e := save.Verified(filepath.Join(tmp, "result"+out), d.Output, r.Proof.Bytes, r.Proof.Digest)
		if e != nil {
			return "", e
		}
		result := map[string]any{"state": "completed", "task_id": task, "operation": d.Operation, "output": d.Output, "input_sha256": digest, "resource_version": revision, "verification": r.Proof, "visual_layout_checked": false}
		if r.TitleSize != nil {
			result["title_size_pt"] = *r.TitleSize
		}
		if d.Operation == "ocr" {
			result["recognition_verified"] = false
		}
		b, e := json.Marshal(result)
		return string(b), e
	})
}

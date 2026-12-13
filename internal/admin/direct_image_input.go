package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"wechat-bot/internal/deepseek"
)

// artifactPreviewPath accepts the basename exposed by artifact_workspace and
// also the canonical absolute output path that the Windows process tool
// reports. Absolute paths remain confined to the current task output folder.
func artifactPreviewPath(outputDir, raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", toolInputError("artifact_output_path_must_be_a_relative_filename")
	}
	path := raw
	if !filepath.IsAbs(path) {
		name, err := artifactOutputName(path)
		if err != nil {
			return "", "", err
		}
		return filepath.Join(outputDir, name), name, nil
	}
	base, err := filepath.Abs(outputDir)
	if err != nil {
		return "", "", toolInputError("artifact_output_path_must_be_a_relative_filename")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", "", toolInputError("artifact_output_path_must_be_a_relative_filename")
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", toolInputError("artifact_output_path_must_be_a_relative_filename")
	}
	name, err := artifactOutputName(rel)
	if err != nil {
		return "", "", err
	}
	return path, name, nil
}

func (m *Manager) directImageInputReady() error {
	c := m.Config()
	if c.Provider != "deepseek" || c.Model != "deepseek-flash" {
		return errors.New("direct_image_input_requires_deepseek_flash")
	}
	if !c.Behavior.ReadImages {
		return errors.New("media_understanding_disabled")
	}
	return nil
}

func (p *permittedTools) viewArtifactImage(ctx context.Context, raw json.RawMessage) (string, error) {
	if !p.manager.Config().Behavior.DirectImageInput {
		return "", toolInputError("direct_image_input_disabled")
	}
	if err := p.manager.directImageInputReady(); err != nil {
		return "", err
	}
	var in struct {
		Asset  string `json:"asset_id"`
		Source string `json:"source_message_id"`
		Path   string `json:"path"`
	}
	if json.Unmarshal(raw, &in) != nil || (in.Asset == "") == (in.Path == "") {
		return "", toolInputError("choose_one_asset_id_or_output_basename")
	}
	task, err := p.artifactTaskKey("")
	if err != nil || p.checkArtifactTask(ctx, task) != nil {
		return "", toolInputError("artifact_task_not_authorized")
	}
	var data []byte
	var source mediaAsset
	label := "原图素材 " + in.Asset
	if in.Asset != "" {
		a, e := p.artifactAsset(in.Asset, in.Source)
		if e != nil {
			return "", e
		}
		source = a
		f, e := p.manager.openVerifiedAsset(ctx, a)
		if e != nil {
			return "", e
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, (32<<20)+1))
	} else {
		_, out, e := p.artifactTaskPaths(task)
		if e != nil {
			return "", e
		}
		path, name, e := artifactPreviewPath(out, in.Path)
		if e != nil {
			return "", e
		}
		data, _, err = fileBytesAndHash(ctx, path, 32<<20)
		label = "当前任务生成图片/成品预览 " + name
	}
	if err != nil {
		return "", err
	}
	if in.Asset != "" {
		current, e := p.artifactAsset(in.Asset, in.Source)
		if e != nil || current.Hash != source.Hash || int64(len(data)) != source.Bytes || namedSpeechSHA(data) != source.Hash {
			return "", toolInputError("artifact_source_changed")
		}
	}
	if err = p.checkArtifactTask(ctx, task); err != nil {
		return "", err
	}
	if !p.manager.Config().Behavior.DirectImageInput || p.manager.directImageInputReady() != nil {
		return "", toolInputError("direct_image_input_disabled")
	}
	if err = deepseek.AttachImage(ctx, label, deepseek.Image{Data: data}); err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]any{"image_attached": true, "label": label, "bytes": len(data), "mode": "main_model_direct", "instruction": "真实图片将在下一次模型请求中直接显示；请自行观察，不会另调用视觉描述模型。"})
	return string(b), nil
}

func (p *permittedTools) inspectDocumentDirect(ctx context.Context, raw json.RawMessage) (string, error) {
	if !p.manager.Config().Behavior.DirectImageInput || p.manager.directImageInputReady() != nil {
		return "", toolInputError("direct_image_input_disabled")
	}
	var in struct {
		Asset  string `json:"artifact_id"`
		Source string `json:"source_message_id"`
		Layout *bool  `json:"include_layout"`
		Pages  []int  `json:"pages"`
		Offset int    `json:"text_offset"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Asset == "" {
		return "", toolInputError("document_asset_required")
	}
	// No silent page slicing: original-file mode reports its actual coverage.
	policy, _, err := p.newDocumentWorkshopPolicy(ctx, "document.inspect", raw)
	if err != nil {
		return "", err
	}
	a := policy.materialized[0]
	config := p.manager.runtimeConfig()
	check := func() error {
		if modelForBilling(p.manager.runtimeConfig()) != modelForBilling(config) {
			return toolInputError("document_model_changed")
		}
		if !p.manager.Config().Behavior.DirectImageInput || p.manager.directImageInputReady() != nil {
			return toolInputError("direct_image_input_disabled")
		}
		return policy.checkRequest(ctx)
	}
	data, err := p.readArtifactInput(ctx, a, 100<<20)
	if err != nil {
		return "", err
	}
	if err = check(); err != nil {
		return "", err
	}
	if strings.HasPrefix(http.DetectContentType(data), "image/") {
		if err := deepseek.AttachImage(ctx, a.Filename, deepseek.Image{Data: data}); err != nil {
			return "", err
		}
		return `{"mode":"deepseek_original_image","image_attached":true,"instruction":"下一次模型请求直接载入原图，请自行理解。"}`, nil
	}
	model, err := p.manager.inMemoryModel(config)
	if err != nil {
		return "", err
	}
	defer model.CloseIdleConnections()
	layout := strings.EqualFold(filepath.Ext(a.Filename), ".xlsx")
	if in.Layout != nil {
		layout = *in.Layout
	}
	if err = check(); err != nil {
		return "", err
	}
	reused, err := model.AttachDocument(deepseek.WithRequestGuard(ctx, func(context.Context) error { return check() }), a.Filename, data, layout)
	if err != nil {
		return "", err
	}
	if err = check(); err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]any{"mode": "deepseek_original_file", "document_attached": true, "upload_reused": reused, "artifact_id": in.Asset, "bytes": len(data), "requested_pages": in.Pages, "coverage": "original_document", "instruction": "下一次模型请求将直接收到原文档。按当前用户要求理解；pages表示重点页，原文件接口不裁页。文件仅在下一次成功请求携带，需复查时再次调用；不要将上传成功当作已读懂。"})
	return string(b), nil
}

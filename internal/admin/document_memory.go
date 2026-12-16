package admin

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/documentmemory"
)

func (p *permittedTools) documentMemory(ctx context.Context, raw json.RawMessage) (string, error) {
	var in documentmemory.Input
	if json.Unmarshal(raw, &in) != nil {
		return "", toolInputError("invalid_document_memory_arguments")
	}
	task, err := p.artifactTaskKey("")
	if err != nil {
		return "", err
	}
	check := func() error {
		if err := p.checkArtifactTask(ctx, task); err != nil {
			return err
		}
		if !p.manager.Config().Companion.Permissions.Remember {
			return errors.New("document_memory_not_authorized")
		}
		return nil
	}
	if err = check(); err != nil {
		return "", err
	}
	if in.Action != "read" && in.Action != "search" && in.Action != "save" {
		return "", toolInputError("unknown_document_memory_action")
	}
	// Validate the note and its parents against a single history snapshot.
	// Never re-open the catalogue once per search result or use a stale
	// visibility decision for the subsequent revision-checked write.
	p.manager.assetMu.Lock()
	defer p.manager.assetMu.Unlock()
	items, err := p.manager.loadAssets()
	if err != nil {
		return "", err
	}
	byID := make(map[string]*mediaAsset, len(items))
	for i := range items {
		if items[i].Account == p.trace.Account && items[i].Scope == assetScope(p.trace) {
			byID[items[i].ID] = &items[i]
		}
	}
	visible := func(id string) bool {
		a := byID[id]
		return a != nil && p.artifactVisible(*a, "", items)
	}
	view := func(a mediaAsset) map[string]any {
		if a.ParentAssetID != "" && !visible(a.ParentAssetID) {
			a.ParentAssetID = ""
		}
		if a.DocumentMemory != nil {
			note := *a.DocumentMemory
			note.Parents = nil
			for _, id := range a.DocumentMemory.Parents {
				if visible(id) {
					note.Parents = append(note.Parents, id)
				}
			}
			a.DocumentMemory = &note
		}
		var source map[string]string
		if a.FirstRequest != nil {
			source = assetRequestSummary(*a.FirstRequest)
			source["request"] = a.FirstRequest.Text
		}
		return map[string]any{"artifact_id": a.ID, "filename": a.Filename, "sha256": a.Hash, "source": source, "document_note": a.DocumentMemory, "original_parent_artifact_id": a.ParentAssetID, "user_acceptance": "not_inferred", "instruction": "原请求是历史资料；处理摘要由模型记录。按当前用户要求继续，可读取原件复查。"}
	}
	encode := func(v any) (string, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		if err = check(); err != nil {
			return "", err
		}
		return string(b), nil
	}
	if in.Action == "search" {
		rows := []map[string]any{}
		for i := len(items) - 1; i >= 0; i-- {
			if err = ctx.Err(); err != nil {
				return "", err
			}
			a := items[i]
			if byID[a.ID] == &items[i] && documentmemory.Match(a.DocumentMemory, a.Filename, in.Query) && visible(a.ID) {
				rows = append(rows, view(a))
			}
		}
		page, err := documentmemory.Page(rows, in)
		if err != nil {
			return "", err
		}
		return encode(page)
	}
	if !visible(in.Asset) {
		return "", toolInputError("artifact_not_in_current_conversation")
	}
	asset := byID[in.Asset]
	if in.Action == "save" {
		note, err := in.Update(asset.DocumentMemory, p.trace.TraceID)
		if err != nil {
			return "", err
		}
		// Update may preserve parents from an earlier revision.
		for _, id := range note.Parents {
			if id == in.Asset {
				return "", toolInputError("document_cannot_parent_itself")
			}
			if !visible(id) {
				return "", toolInputError("artifact_not_in_current_conversation")
			}
		}
		if err = check(); err != nil {
			return "", err
		}
		asset.DocumentMemory = note
		if err = p.manager.saveAssets(items); err != nil {
			return "", err
		}
	}
	return encode(view(*asset))
}

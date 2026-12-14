package station

import (
	"context"
	"encoding/json"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
)

func workspaceDocumentTool(p discoveredToolPackage) mcptools.Tool {
	return documentbridge.Tool(p.Files["runtime/pdf/modules.zip"] != "", p.Files["runtime/ocr/tesseract/tesseract.exe"] != "")
}

func (t *localToolSet) callWorkspaceDocument(ctx context.Context, raw json.RawMessage) (string, error) {
	access, _, err := t.nativeAccess(ctx)
	if err != nil {
		return "", errDirectoryDenied
	}
	p, err := t.workshopPackage(documentWorkshop, false)
	if err != nil {
		return "", err
	}
	validate := func(ctx context.Context) error {
		t.native.used = true
		t.native.documentUsed = true
		return t.ValidateGenerationSources(ctx)
	}
	watch := func(ctx context.Context) error {
		if _, err := t.workshopPackage(documentWorkshop, false); err != nil {
			return err
		}
		_, _, err := t.nativeAccess(ctx)
		return err
	}
	pkg := documentbridge.Package{Directory: p.directory, Files: p.Files}
	return pkg.Invoke(ctx, access, t.native.approval.Targets[t.native.caller], "projects", t.native.document.Python, raw, validate, watch)
}

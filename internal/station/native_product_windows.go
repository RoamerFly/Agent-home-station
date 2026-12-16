package station

import (
	"context"
	"encoding/json"
	"io"

	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"
)

func workspaceDocumentOutputTool(p discoveredToolPackage) mcptools.Tool {
	return documentbridge.OutputTool(p.Files["runtime/pdf/modules.zip"] != "", p.Files["runtime/ocr/tesseract/tesseract.exe"] != "")
}

func (t *localToolSet) productWriter(ctx context.Context, kind workshop, approved workshopApproval) portablebridge.Save {
	return func(path string, src io.Reader, size int64, digest string) (string, error) {
		id := localCheckpointKey(kind.stem+"-product", t.nativeGrantKey(), approved.Revision, t.traceID, path, digest)
		return projecttask.SaveProduct(ctx, id, path, src, size, digest, func(_ int64, args json.RawMessage) (string, error) {
			body, e := json.Marshal(map[string]any{"operation": "server_write", "parameters": args})
			if e != nil {
				return "", e
			}
			return t.callNativeChange(ctx, nativeChangeName, body)
		})
	}
}
func (t *localToolSet) callWorkspaceProduct(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	access, _, err := t.nativeAccess(ctx)
	if err != nil || t.traceID == "" {
		return "", errDirectoryDenied
	}
	kind, approved, used := audioWorkshop, t.native.audio, &t.native.audioUsed
	if name == nativeDocumentOutputName {
		kind, approved, used = documentOutputWorkshop, t.native.output, &t.native.outputUsed
	} else if name != nativeAudioName {
		return "", errDirectoryDenied
	}
	release := t.projectTools.markActive(kind.id)
	defer release()
	p, err := t.workshopPackage(kind, false)
	if err != nil {
		return "", err
	}
	n := t.native
	validate := func(c context.Context) error {
		n.used, *used = true, true
		return t.ValidateGenerationSources(c)
	}
	watch := func(c context.Context) error {
		if _, err := t.workshopPackage(kind, false); err != nil {
			return err
		}
		_, _, err := t.nativeAccess(c)
		return err
	}
	pkg := portablebridge.Package{Directory: p.directory, Files: p.Files}
	in := portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Python: approved.Python, Validate: validate, Watch: watch}
	save := t.productWriter(ctx, kind, approved)
	if kind == documentOutputWorkshop {
		return documentbridge.Package(pkg).Output(ctx, in, raw, save)
	}
	return audiobridge.Invoke(ctx, pkg, in, raw, save)
}

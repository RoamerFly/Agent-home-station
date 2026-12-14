package station

import (
	"context"
	"encoding/json"
	"io"

	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"
)

func (t *localToolSet) callWorkspaceAudio(ctx context.Context, raw json.RawMessage) (string, error) {
	access, _, err := t.nativeAccess(ctx)
	if err != nil || t.traceID == "" {
		return "", errDirectoryDenied
	}
	release := t.projectTools.markActive(audioPackage)
	defer release()
	p, err := t.workshopPackage(audioWorkshop, false)
	if err != nil {
		return "", err
	}
	n := t.native
	validate := func(c context.Context) error {
		n.used, n.audioUsed = true, true
		return t.ValidateGenerationSources(c)
	}
	watch := func(c context.Context) error {
		if _, err := t.workshopPackage(audioWorkshop, false); err != nil {
			return err
		}
		_, _, err := t.nativeAccess(c)
		return err
	}
	pkg := portablebridge.Package{Directory: p.directory, Files: p.Files}
	in := portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Python: n.audio.Python, Validate: validate, Watch: watch}
	return audiobridge.Invoke(ctx, pkg, in, raw, func(path string, src io.Reader, size int64, digest string) (string, error) {
		id := localCheckpointKey("audio-product", t.nativeGrantKey(), n.audio.Revision, t.traceID, path, digest)
		return projecttask.SaveProduct(ctx, id, path, src, size, digest, func(_ int64, args json.RawMessage) (string, error) {
			body, e := json.Marshal(map[string]any{"operation": "server_write", "parameters": args})
			if e != nil {
				return "", e
			}
			return t.callNativeChange(ctx, nativeChangeName, body)
		})
	})
}

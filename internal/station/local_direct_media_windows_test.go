//go:build windows

package station

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/pluginruntime"
)

func TestLocalDirectMediaRequiresDocumentPackage(t *testing.T) {
	f, host := newLocalVisionConfigurationFixture(t, false)
	helper, err := filepath.Abs(filepath.Join("..", "..", "scripts", "windows_plugin_host.pyw"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler.chat.projectTools.options.WindowsHelper = helper
	tools := noticeToolSet(t, f, "read-media", true)
	tools.directMedia = &deepseek.Client{}
	asset := liveProgramArtifact(t, f, []byte("\x89PNG\r\n\x1a\nsynthetic"), "test.png")
	args, _ := json.Marshal(map[string]any{"artifact_id": asset.ID})
	ctx, clear := deepseek.WithImageSession(t.Context())
	defer clear()
	call := func(allowed bool) {
		t.Helper()
		result, err := tools.Call(ctx, localDocumentInspectTool, args)
		if allowed && (err != nil || !strings.Contains(result, "deepseek_original_media")) || !allowed && (err == nil || result != "") {
			t.Fatal(allowed, result, err)
		}
	}
	call(false)
	const id = pluginruntime.DocumentWorkshopID
	prepared, err := host.store.Prepare(ctx, filepath.Join(stationMediaCatalog(t), id))
	if err != nil {
		t.Fatal(err)
	}
	item, err := host.store.Install(ctx, prepared.Token, prepared.Digest, []string{"artifact.read", "artifact.write"})
	if err != nil {
		t.Fatal(err)
	}
	call(false)
	item, err = host.store.SetEnabled(ctx, id, item.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	call(true)
	item, err = host.store.SetEnabled(ctx, id, item.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if tools.ValidateGenerationSources(ctx) == nil {
		t.Fatal("stale document package retained")
	}
	if _, err = host.store.SetEnabled(ctx, id, item.Revision, true); err != nil {
		t.Fatal(err)
	}
	call(false)
}

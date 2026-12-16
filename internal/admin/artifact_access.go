package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/workspacefs"
)

// A foreground turn has no scheduler ID. For durable work the opaque
// directory name alone is never proof that the task still belongs to us.
func (p *permittedTools) artifactTaskAllowed() bool {
	if !p.artifactPipelineAllowed() || p.trace.Channel != "wechat" {
		return false
	}
	if p.trace.TaskID == "" {
		return true
	}
	t, ok := p.manager.agent.lookupTask(p.trace.TaskID, p.trace.Account, p.trace.Thread)
	return ok && t.Sender == p.trace.Sender && p.manager.agentTaskActive(p.trace)
}

func (p *permittedTools) checkArtifactTask(ctx context.Context, task string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := p.artifactTaskKey("")
	if err != nil || current != task || !p.artifactTaskAllowed() {
		return toolInputError("artifact_task_not_authorized")
	}
	return nil
}

// Group members may share retained attachments. A private-chat request must
// match both the source and the sender on the same history entry, unless it
// explicitly quotes that message or the bot itself sent the file there.
func (p *permittedTools) artifactSourceAllowed(a mediaAsset, source string) bool {
	group := strings.HasSuffix(p.trace.Thread, "@chatroom")
	q := p.trace.QuotedSource
	matches := func(r assetRequest) bool {
		if source != "" && r.TraceID != source {
			return false
		}
		return group || r.RequesterID == p.trace.Sender || r.SentFile ||
			q != nil && q.MessageID != "" && q.Account == p.trace.Account && q.Thread == p.trace.Thread && q.MessageID == r.TraceID
	}
	if a.FirstRequest != nil && matches(*a.FirstRequest) {
		return true
	}
	for _, r := range a.Requests {
		if matches(r) {
			return true
		}
	}
	return false
}

func (p *permittedTools) checkArtifactSource(ctx context.Context, a ArtifactMaterialized) error {
	if err := p.checkArtifactTask(ctx, a.TaskID); err != nil {
		return err
	}
	current, err := p.artifactAsset(a.AssetID, a.sourceID)
	if err != nil || current.Hash != a.SHA256 || current.Bytes != a.Bytes || current.Filename != a.Filename || current.MIME != a.MIME {
		return toolInputError("artifact_source_changed")
	}
	return ctx.Err()
}

// A task script may edit a materialized copy. Do not attach, inspect or
// publish a derivative of those edits under the retained original's identity.
func (p *permittedTools) checkArtifactInput(ctx context.Context, a ArtifactMaterialized) error {
	if err := p.checkArtifactSource(ctx, a); err != nil {
		return err
	}
	f, err := openArtifactFile(a.InputPath, a.Bytes)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(&uploadContextReader{ctx: ctx, reader: f}, a.Bytes+1))
	if err != nil || n != a.Bytes || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return toolInputError("artifact_input_changed")
	}
	return ctx.Err()
}

func (p *permittedTools) readArtifactInput(ctx context.Context, a ArtifactMaterialized, limit int64) ([]byte, error) {
	data, digest, err := fileBytesAndHash(ctx, a.InputPath, limit)
	if err != nil {
		return nil, err
	}
	if digest != a.SHA256 || int64(len(data)) != a.Bytes {
		return nil, toolInputError("artifact_input_changed")
	}
	if err := p.checkArtifactSource(ctx, a); err != nil {
		return nil, err
	}
	return data, nil
}

// Check the opened handle too: a hard link looks like a regular file even
// when its other name is outside the task's output directory.
func openArtifactFile(path string, limit int64) (*os.File, error) {
	unsafe := toolInputError("artifact_output_not_a_safe_regular_file")
	root, err := workspacefs.OpenPath(filepath.Dir(path))
	if err != nil {
		return nil, unsafe
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > limit {
		return nil, unsafe
	}
	f, err := workspacefs.OpenRegular(root, name)
	if err != nil {
		return nil, unsafe
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || info.Size() != opened.Size() || !artifactSingleLink(f) {
		f.Close()
		return nil, unsafe
	}
	return f, nil
}

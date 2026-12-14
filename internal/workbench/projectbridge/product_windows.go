package projectbridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// CreateProduct only accepts bytes supplied by the application. Upload IDs,
// offsets and prefix digests never come from a chat argument.
func (g Chat) CreateProduct(ctx context.Context, caller, tools string, catalog pluginhost.ToolCatalog, turn string, ordinal int, path string, src io.Reader, size int64, digest string, check func(context.Context) error, log func(tooltask.Request, *tooltask.Receipt) error) (string, error) {
	if !g.Allows("server_write") || size <= 0 {
		return "", tooltask.ErrDenied
	}
	id := fmt.Sprintf("product-%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", g.ID, turn, ordinal))))
	return projecttask.SaveProduct(ctx, id, path, src, size, digest, func(offset int64, raw json.RawMessage) (string, error) {
		return g.invoke(ctx, caller, tools, catalog, fmt.Sprintf("%s-%d", id, offset), ordinal, "server_write", raw, check, log, true)
	})
}

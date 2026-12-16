package projecttask

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"wechat-bot/internal/tooltask"
)

// SaveProduct builds only server_write requests. Hosts supply verified
// receipts from their own authorization and write history implementations.
func SaveProduct(ctx context.Context, id, path string, src io.Reader, size int64, digest string, submit func(offset int64, params json.RawMessage) (string, error)) (string, error) {
	if !validChangePath(path) || !idPattern.MatchString(id) || size <= 0 {
		return "", tooltask.ErrInvalid
	}
	const chunk = 4 << 20
	buf := make([]byte, min(int64(chunk), size))
	h := sha256.New()
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		part := buf[:min(int64(chunk), size-offset)]
		if _, err := io.ReadFull(src, part); err != nil {
			return "", err
		}
		body := map[string]any{"path": path, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(part)}
		if size > chunk {
			prefix := ""
			if offset > 0 {
				prefix = fmt.Sprintf("%x", h.Sum(nil))
			}
			body["upload"] = map[string]any{"id": id, "offset": offset, "prefix_sha256": prefix, "total_bytes": size, "sha256": digest}
		}
		h.Write(part)
		raw, e := json.Marshal(body)
		if e != nil {
			return "", e
		}
		reply, e := submit(offset, raw)
		if e != nil {
			return "", e
		}
		offset += int64(len(part))
		var r tooltask.Receipt
		if tooltask.Decode([]byte(reply), &r) != nil || len(r.Artifacts) != 1 || r.Artifacts[0].Bytes != offset || r.Artifacts[0].SHA256 != fmt.Sprintf("%x", h.Sum(nil)) {
			return "", errors.New("成品未核实，请检查新文件名是否已存在，并核对项目操作记录")
		}
		if offset == size && r.State == "completed" && r.Artifacts[0].SHA256 == digest {
			return r.TaskID, nil
		}
		if r.State != "partial" || r.Artifacts[0].Ref != "staged" || r.Progress.Processed != offset {
			return "", tooltask.ErrChanged
		}
	}
	return "", tooltask.ErrChanged
}

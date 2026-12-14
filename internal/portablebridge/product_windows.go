package portablebridge

import (
	"crypto/sha256"
	"fmt"
	"io"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/tooltask"
)

type Save func(path string, source io.Reader, size int64, digest string) (string, error)

// Publish only a pinned copy of the file whose digest the tool reported.
func (save Save) Verified(source, target string, size int64, digest string) (string, error) {
	if save == nil || size <= 0 {
		return "", tooltask.ErrInvalid
	}
	file, e := localinput.Open(source)
	if e != nil {
		return "", tooltask.ErrChanged
	}
	defer file.Close()
	h := sha256.New()
	if n, e := io.Copy(h, io.NewSectionReader(file, 0, file.Size)); e != nil || n != size || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return "", tooltask.ErrChanged
	}
	return save(target, file, size, digest)
}

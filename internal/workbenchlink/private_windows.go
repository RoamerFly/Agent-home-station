package workbenchlink

import "wechat-bot/internal/winprivate"

// Keep the original record entropy and ciphertext format.
func Protect(path string, in []byte, seal bool) ([]byte, error) {
	return winprivate.Protect(path, in, seal)
}

// Package winprivate binds private records to the current Windows account.
package winprivate

import (
	"crypto/sha256"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errStorage = errors.New("private record unavailable")

// Bind each encrypted record to the current Windows user, app and record ID.
func Protect(path string, in []byte, seal bool) ([]byte, error) {
	if len(in) == 0 || uint64(len(in)) > 1<<32-1 {
		return nil, errStorage
	}
	entropy := sha256.Sum256([]byte(path))
	input := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	extra := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errStorage
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	return append([]byte(nil), unsafe.Slice(out.Data, int(out.Size))...), nil
}

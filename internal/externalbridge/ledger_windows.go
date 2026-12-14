package externalbridge

import (
	"encoding/json"
	"errors"
	"os"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/winprivate"
)

// PrivateLedger protects provider tickets under the current Windows account.
// Lock only the local transaction, never a remote request.
func PrivateLedger(path string) Ledger {
	return func(update func(*[]Record) error) ([]Record, error) {
		fail := errors.New("无法读写本账号的外部工具任务，请检查数据目录和 Windows 用户")
		unlock, e := hostfile.Lock(path + ".lock")
		if e != nil {
			return nil, fail
		}
		defer unlock()
		var rows []Record
		b, e := os.ReadFile(path)
		if e == nil {
			b, e = winprivate.Protect(path, b, false)
			if e != nil || json.Unmarshal(b, &rows) != nil {
				return nil, fail
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, fail
		}
		if update == nil {
			return rows, nil
		}
		if e = update(&rows); e != nil {
			return nil, e
		}
		b, e = json.Marshal(rows)
		if e == nil {
			b, e = winprivate.Protect(path, b, true)
		}
		if e != nil || hostfile.WritePrivate(path, b) != nil {
			return nil, fail
		}
		return rows, nil
	}
}

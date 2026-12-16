package comfybridge

import (
	"encoding/json"
	"errors"
	"os"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/winprivate"
)

var errStorage = errors.New("无法读写本账号的 ComfyUI 私有记录，请核对 Windows 用户和数据目录")

// PrivateLedger uses the caller's private record path. A revoked session
// can finish recording its own receipt but never acquire another owner's.
func PrivateLedger(path string) Ledger {
	return func(r *Record, create bool) ([]Record, error) {
		unlock, e := hostfile.Lock(path + ".lock")
		if e != nil {
			return nil, errStorage
		}
		defer unlock()
		var rows []Record
		if e = loadLedger(path, &rows); e != nil {
			return nil, e
		}
		if r == nil {
			return rows, nil
		}
		for i, v := range rows {
			if v.ID != r.ID {
				continue
			}
			if create {
				return nil, errors.New("本次提交已登记，请用 jobs 核对原任务，勿重复提交")
			}
			rows[i] = *r
			return rows, saveLedger(path, rows)
		}
		if !create {
			return nil, errStorage
		}
		rows = append(rows, *r)
		return rows, saveLedger(path, rows)
	}
}

func loadLedger(path string, out *[]Record) error {
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e == nil {
		b, e = winprivate.Protect(path, b, false)
	}
	if e != nil || json.Unmarshal(b, out) != nil {
		return errStorage
	}
	return nil
}
func saveLedger(path string, rows []Record) error {
	b, e := json.Marshal(rows)
	if e == nil {
		b, e = winprivate.Protect(path, b, true)
	}
	if e != nil || hostfile.WritePrivate(path, b) != nil {
		return errStorage
	}
	return nil
}

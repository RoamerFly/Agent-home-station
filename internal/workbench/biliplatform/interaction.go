package biliplatform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
)

type Permit interface {
	Prior() string
	Reserve() error
	Finish(string) error
	Close()
}

// Interaction owns the compatibility receipt format. The caller supplies the
// account-verified write and the same canonical arguments used by old journals.
type Interaction struct {
	Path, MID, BVID, Action, Kind, DynamicID, Root, Target, RequestID string
	Args                                                              []byte
	Liked, Automatic                                                  bool
	Before                                                            func() error
	After                                                             func(string) error
	Claim                                                             func(string) (Permit, error)
	Skipped, Paused, Missing                                          func(error) bool
	Cleanup                                                           func() any
	Write                                                             func(func() error) (map[string]any, error)
}

func (in Interaction) Execute(ctx context.Context) (map[string]any, error) {
	var err error
	mid, bvid, path, args := in.MID, in.BVID, in.Path, in.Args
	fp := sha256.Sum256(append([]byte(mid+"\x00"), args...))
	fingerprint := hex.EncodeToString(fp[:])
	// Claim the request before reading its journal. The account lease alone
	// cannot serialize two different accounts reusing the same request ID.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	unlock, err := hostfile.TryLock(path + ".lock")
	if err != nil {
		return nil, errors.New("暂时无法独占此操作记录，请稍后用原请求编号核对")
	}
	defer unlock()
	raw, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, errors.New("原操作记录无法读取")
	}
	if readErr == nil {
		var saved map[string]any
		if json.Unmarshal(raw, &saved) != nil {
			return nil, errors.New("原操作记录无法读取")
		}
		if saved["fingerprint"] != fingerprint {
			return nil, errors.New("请求编号已用于其他操作或账号")
		}
		if saved["comments_closed"] != true {
			// Older records used "accepted" for a target already gone.
			// Keep the original idempotency key without granting a block.
			if in.Action == "delete" && biliMap(saved["result"])["already_deleted"] == true {
				markBiliDeleteMissing(saved)
			}
			return saved, nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	pending := map[string]any{"state": "unknown", "request_id": in.RequestID, "fingerprint": fingerprint, "bvid": bvid, "dynamic_id": in.DynamicID, "kind": in.Kind, "root": in.Root, "target": in.Target, "account_mid": mid, "action": in.Action}
	var permit Permit
	if in.Claim != nil {
		work := bvid
		if in.Kind == "dynamic" {
			work = bilibili.DynamicWork(in.DynamicID)
		}
		permit, err = in.Claim(work)
		if err != nil {
			return nil, err
		}
		defer permit.Close()
		if in.Automatic {
			if prior := permit.Prior(); prior != "" {
				return map[string]any{"state": "not_submitted", "existing_outcome": prior}, nil
			}
		}
	}
	if in.Action == "like" {
		pending["liked"] = in.Liked
	}
	check := in.Before
	started := false
	before := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if permit != nil {
			if err := permit.Reserve(); err != nil {
				return err
			}
		}
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		raw, _ := json.Marshal(pending)
		if err := hostfile.WritePrivate(path, raw); err != nil {
			return errors.New("互动操作暂时无法登记")
		}
		started = true
		return nil
	}
	data, err := in.Write(before)
	missing := in.Action == "delete" && data["already_deleted"] == true
	if permit != nil {
		state := "accepted"
		if missing {
			state = "not_submitted"
		} else if err != nil {
			state = "uncertain"
			if !started || CommentsClosed(err) || in.Missing(err) || in.Paused(err) {
				state = "not_submitted"
			}
		}
		if e := permit.Finish(state); e != nil {
			return nil, errors.New("本机互动记录写入失败，请先核对平台结果")
		}
	}
	if err != nil {
		pending["error"] = err.Error()
		if in.Skipped(err) {
			pending["cleanup_skipped"] = true
		}
		if CommentsClosed(err) {
			pending["comments_closed"] = true
			pending["state"] = "comments_closed"
		}
		if in.Missing(err) {
			pending["target_unavailable"] = true
		}

		if started && (pending["target_unavailable"] == true || pending["comments_closed"] == true || in.Paused(err)) {
			// A platform precondition/rate rejection is definitive. The
			// worker may retry after the published wait. Other submission
			// errors retain the existing uncertain receipt.
			if removeErr := os.Remove(path); removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
				started = false
			}
		}
		if !started && pending["comments_closed"] == true {
			return pending, nil
		}
		if !started {
			pending["state"] = "not_submitted"
			return pending, nil
		}
	} else if missing {
		pending["result"] = data
		markBiliDeleteMissing(pending)
	} else {
		pending["state"] = "accepted"
		if !started {
			pending["matched"] = true
		}
		pending["result"] = Wire(data)
		if in.Cleanup != nil {
			pending["cleanup_record"] = in.Cleanup()
		}
	}
	raw, err = json.Marshal(pending)
	if err != nil {
		return nil, errors.New("回执编码失败，请先核对平台结果")
	}
	if err := hostfile.WritePrivate(path, raw); err != nil {
		return nil, errors.New("平台操作已执行，回执保存失败；请先核对平台记录")
	}
	if pending["state"] == "accepted" && in.After != nil {
		if err := in.After(mid); err != nil {
			pending["round_warning"] = "平台已接受操作，执行回合暂未同步"
		}
	}
	return pending, nil
}
func markBiliDeleteMissing(receipt map[string]any) {
	receipt["state"] = "not_submitted"
	receipt["target_unavailable"] = true
	receipt["error"] = "评论已不存在，未确认本次删除"
	delete(receipt, "cleanup_record")
}

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"wechat-bot/internal/componentactivity"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

const historyRoot = ".component-history"
const journalFile = "state.json"

type stored struct {
	Name string   `json:"folder"`
	Tree snapshot `json:"tree"`
}
type transition struct {
	Before stored `json:"before"`
	After  stored `json:"after"`
}
type journal struct {
	Removed *stored     `json:"removed,omitempty"`
	ID      string      `json:"id"`
	Active  snapshot    `json:"active"`
	Backups []stored    `json:"backups"`
	Pending *transition `json:"pending,omitempty"`
}

var storedName = regexp.MustCompile(`^program-[0-9a-f]{32}$`)

func freshName() string {
	var b [16]byte
	rand.Read(b[:])
	return "program-" + hex.EncodeToString(b[:])
}
func readJournal(history *os.Root, id string) (journal, error) {
	var j journal
	if _, err := history.Lstat(journalFile); os.IsNotExist(err) {
		return journal{ID: id}, nil
	}
	_, err := decodeManifest(history, journalFile, &j)
	if err != nil || j.ID != id {
		return j, errors.New("切换记录无效，请保留当前程序和备份")
	}
	if j.Removed != nil && (!storedName.MatchString(j.Removed.Name) || j.Pending != nil || j.Removed.Tree != j.Active) {
		return j, errors.New("移除记录与程序版本不匹配")
	}
	for _, r := range j.Backups {
		if !storedName.MatchString(r.Name) {
			return j, errors.New("备份目录标识无效")
		}
	}
	if t := j.Pending; t != nil && (!storedName.MatchString(t.Before.Name) || !storedName.MatchString(t.After.Name) || t.Before.Name == t.After.Name) {
		return j, errors.New("切换目录标识无效")
	}
	return j, nil
}
func (j journal) save(history *os.Root) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(filepath.Join(history.Name(), journalFile), b)
}
func ensureMatch(base *os.Root, path string, c component, want snapshot) error {
	got, err := snapshotAt(base, path, c)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("程序与切换记录不一致，请先核对版本")
	}
	return nil
}
func historyPath(c component, name string) string { return filepath.Join(historyRoot, c.ID, name) }

// Restore exactly the pre-switch tree. Unexpected files are never replaced.
// A pending record stays durable until both the move and verification finish.
func (j *journal) recover(base, history *os.Root, c component) error {
	t := j.Pending
	if t == nil {
		return errors.New("没有中断的切换")
	}
	active := filepath.FromSlash(c.Folder)
	backup := historyPath(c, t.Before.Name)
	incoming := historyPath(c, t.After.Name)
	_, e := base.Lstat(backup)
	if e == nil {
		if err := ensureMatch(base, backup, c, t.Before.Tree); err != nil {
			return err
		}
		if _, err := base.Lstat(active); err == nil {
			// A new program may already have accepted work before the installer
			// exited. Do not detach that program from its outstanding receipts.
			if _, err = activityCheck(base, c, false); err != nil {
				return err
			}
			if err = ensureMatch(base, active, c, t.After.Tree); err != nil {
				return err
			}
			if _, e = base.Lstat(incoming); !os.IsNotExist(e) {
				return errors.New("恢复目录已被占用，保留双方程序")
			}
			if err = base.Rename(active, incoming); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := base.Rename(backup, active); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if err := ensureMatch(base, active, c, t.Before.Tree); err != nil {
		return err
	}
	j.Pending = nil
	return j.save(history)
}

func (j *journal) swap(base, history *os.Root, c component, t transition, rollback bool) error {
	active := filepath.FromSlash(c.Folder)
	backup := historyPath(c, t.Before.Name)
	incoming := historyPath(c, t.After.Name)
	if _, err := activityCheck(base, c, false); err != nil {
		return err
	}
	if _, err := base.Lstat(backup); !os.IsNotExist(err) {
		return errors.New("备份位置被占用")
	}
	j.Pending = &t
	if err := j.save(history); err != nil {
		return err
	}
	err := base.Rename(active, backup)
	if err == nil {
		err = base.Rename(incoming, active)
	}
	if err == nil {
		err = ensureMatch(base, active, c, t.After.Tree)
	}
	// Leave Pending durable until the selected batch passes its startup check.
	if err == nil && c.verifyStart && !rollback {
		err = offlineCheck(base, c)
		if err == nil {
			err = ensureMatch(base, active, c, t.After.Tree)
		}
	}
	if err == nil {
		next := *j
		next.Pending = nil
		next.Active = t.After.Tree
		if rollback {
			next.Backups = next.Backups[:len(next.Backups)-1]
		} else {
			next.Backups = append(next.Backups, t.Before)
		}
		err = next.save(history)
		if err == nil {
			fmt.Printf("已切换 %s %s → %s。原程序保留在 %s\n", c.ID, t.Before.Tree.Version, t.After.Tree.Version, backup)
			return nil
		}
	}
	if restore := j.recover(base, history, c); restore != nil {
		return fmt.Errorf("切换失败 %v。自动恢复未完成 %v。请保留 %s，退出相关程序后选择恢复中断", err, restore, history.Name())
	}
	return fmt.Errorf("切换失败，已恢复原程序。%w", err)
}

func versionCheck(want, old string) error {
	if !safeVersion.MatchString(want) || !safeVersion.MatchString(old) {
		return errors.New("请核对版本")
	}
	before := strings.Split(old, ".")
	for i, part := range strings.Split(want, ".") {
		a, e1 := strconv.ParseUint(part, 10, 32)
		b, e2 := strconv.ParseUint(before[i], 10, 32)
		if e1 != nil || e2 != nil {
			return errors.New("版本号无效")
		}
		if a < b {
			return errors.New("所选包版本更低，请使用回退或另建目录")
		}
		if a > b {
			return nil
		}
	}
	return nil
}

func switchProgram(source *os.Root, dest string, c component, action string) error {
	if c.Kind == "station" || !safeID.MatchString(c.ID) || c.Folder != groupFor(c.Kind)+"/"+c.ID {
		return errors.New("只支持单个工作台或公共工具，基础工作站请在新目录试用")
	}
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return err
	}
	defer base.Close()
	active := filepath.FromSlash(c.Folder)
	group, err := workspacefs.OpenExistingDirectory(base, filepath.Dir(active))
	if err != nil {
		return errors.New("请选择已有组合的根目录")
	}
	defer group.Close()
	unlock, err := componentrefs.Lock(group)
	if err != nil {
		return err
	}
	defer unlock()
	if componentactivity.Supported(c.ID) {
		release, e := componentactivity.Lock(filepath.Join(base.Name(), active))
		if e != nil {
			return e
		}
		defer release()
	}
	refs, err := componentrefs.Load(group)
	if err != nil {
		return err
	}
	if c.verifyStart && refs[c.ID].Disabled {
		return errors.New("组件已停用，不启动自检。可选 5 仅更新程序，或启用后再自检")
	}
	if refs[c.ID].Directory != "" {
		return fmt.Errorf("%s 已有外部登记。请先用选项 11 解除登记，原程序和备份均未移动", c.ID)
	}
	// Restoring the original program can itself be needed to resolve an
	// interrupted job. Never start a new version to handle an old receipt.
	if action == "recover" || action == "restore" {
		err = checkIdle(dest, active, c.Entrypoint)
	} else {
		_, err = activityCheck(base, c, false)
	}
	if err != nil {
		return err
	}
	history, err := workspacefs.EnsureDirectory(base, historyPath(c, ""))
	if err != nil {
		return err
	}
	defer history.Close()
	release, err := hostfile.TryLock(filepath.Join(history.Name(), "switch.lock"))
	if err != nil {
		return errors.New("另一个安装助手正在处理此组件，或无法锁定历史目录")
	}
	defer release()
	j, err := readJournal(history, c.ID)
	if err != nil {
		return err
	}
	if action == "recover" {
		return j.recover(base, history, c)
	}
	if j.Pending != nil {
		return errors.New("上次切换中断，请先选择恢复中断")
	}
	items, err := dependencyInventory(base, c.ID)
	if err != nil {
		return err
	}
	if action == "restore" {
		if j.Removed == nil {
			return errors.New("没有助手移出的程序")
		}
		if matches := occurrences(items, c.ID); len(matches) > 1 || len(matches) == 1 && !strings.EqualFold(itemsPath(items, c.ID), active) {
			return errors.New("已有其他同名组件，请先检查目录")
		}
		if err = checkVersionImpact(items, c.ID, j.Active.Version); err != nil {
			return err
		}
		path := historyPath(c, j.Removed.Name)
		if _, e := base.Lstat(path); os.IsNotExist(e) {
			path = active
		}
		if err = checkStoredRequirements(base, path, c, items); err != nil {
			return err
		}
		return j.restoreRemoved(base, history, c)
	}
	if j.Removed != nil {
		return errors.New("组件已移出，请先选 9 恢复原程序")
	}
	if matches := occurrences(items, c.ID); len(matches) != 1 {
		return errors.New("未找到唯一安装，请先检查目录和重复版本")
	}
	current, err := snapshotAt(base, active, c)
	if err != nil {
		return err
	}
	if j.Active.Digest != "" && j.Active != current {
		return errors.New("当前版本已在助手之外发生变化，未自动切换")
	}
	if action == "remove" {
		if err = checkDependents(items, c.ID); err != nil {
			return err
		}
		if _, err = activityCheck(base, c, false); err != nil {
			return err
		}
		j.Active = current
		j.Removed = &stored{freshName(), current}
		if err = j.save(history); err != nil {
			return err
		}
		target := historyPath(c, j.Removed.Name)
		if err = base.Rename(active, target); err != nil {
			j.Removed = nil
			return errors.Join(err, j.save(history))
		}
		fmt.Println("已从组件目录移出，原程序保留在", target)
		return nil
	}
	t := transition{Before: stored{freshName(), current}}
	switch action {
	case "rollback":
		if len(j.Backups) == 0 {
			return errors.New("没有可回退的记录")
		}
		t.After = j.Backups[len(j.Backups)-1]
		if err = checkStoredRequirements(base, historyPath(c, t.After.Name), c, items); err != nil {
			return err
		}
		if err = checkVersionImpact(items, c.ID, t.After.Tree.Version); err != nil {
			return err
		}
		if err = ensureMatch(base, historyPath(c, t.After.Name), c, t.After.Tree); err != nil {
			return err
		}
	case "update":
		if err = checkRequired([]component{c}, items); err != nil {
			return err
		}
		if err = checkVersionImpact(items, c.ID, c.Version); err != nil {
			return err
		}
		if err = versionCheck(c.Version, current.Version); err != nil {
			return err
		}
		if len(c.Members) == 0 {
			return errors.New("请使用含文件校验清单的安装包")
		}
		t.After.Name = freshName()
		if err = stageAndPublish(source, history, t.After.Name, []component{c}, true); err != nil {
			return err
		}
		t.After.Tree, err = snapshotAt(history, t.After.Name, c)
		if err != nil {
			return err
		}
		if t.After.Tree == current {
			// Only remove the newly staged duplicate the installer just created.
			if err = history.RemoveAll(t.After.Name); err != nil {
				return err
			}
			return errors.New("已是同一批程序，未替换")
		}
	default:
		return errors.New("未知切换操作")
	}
	if err = ensureMatch(base, active, c, current); err != nil {
		return err
	}
	if err = j.swap(base, history, c, t, action == "rollback"); err != nil {
		return err
	}
	return nil
}

func itemsPath(items []found, id string) string {
	for _, item := range items {
		if item.ID == id {
			return item.path
		}
	}
	return ""
}
func (j *journal) restoreRemoved(base, history *os.Root, c component) error {
	active := filepath.FromSlash(c.Folder)
	backup := historyPath(c, j.Removed.Name)
	if _, e := base.Lstat(backup); e == nil {
		if _, err := base.Lstat(active); !os.IsNotExist(err) {
			return errors.New("原位置已被占用，未覆盖")
		}
		if err := ensureMatch(base, backup, c, j.Active); err != nil {
			return err
		}
		if err := base.Rename(backup, active); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	// Also handles a stopped process before removal or after restoration.
	if err := ensureMatch(base, active, c, j.Active); err != nil {
		return err
	}
	j.Removed = nil
	return j.save(history)
}

func checkDependents(items []found, id string) error {
	return checkVersionImpact(items, id, "")
}

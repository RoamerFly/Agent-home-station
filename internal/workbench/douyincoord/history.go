package douyincoord

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

type Archive struct {
	Works                           map[string]History
	Unverified, Unreadable, Orphans int
	PartialCatalog                  bool
}

// Counts refer to distinct comments except for rejected source rows and
// inaccessible work files. Do not send the private source data to the UI.
type Report struct {
	Account        string `json:"account"`
	Version        string `json:"version"`
	Changed        int    `json:"changed"`
	Preserved      int    `json:"preserved"`
	Pending        int    `json:"pending"`
	Unverified     int    `json:"unverified"`
	Unreadable     int    `json:"unreadable"`
	Orphans        int    `json:"orphans"`
	PartialCatalog bool   `json:"partial_catalog"`
}

func (a *Archive) Add(work, id string, old State) {
	if !number.MatchString(work) || !number.MatchString(id) {
		a.Unverified++
		return
	}
	if old.Like != "" && old.Like != "liked" && old.Like != "uncertain" && old.Like != "unliked" {
		a.Unverified++
		old.Like = ""
	}
	if old.Reply != "" && (old.Reply != "uncertain" && old.Reply != "accepted" || old.Reply == "accepted" && (!number.MatchString(old.ReplyID) || old.ReplyID == id)) {
		a.Unverified++
		old.Reply, old.ReplyID = "", ""
	}
	if old.Like == "" && old.Reply == "" {
		return
	}
	if a.Works == nil {
		a.Works = map[string]History{}
	}
	if a.Works[work] == nil {
		a.Works[work] = History{}
	}
	a.Works[work][id] = mergeOld(a.Works[work][id], old)
}

func mergeOld(v, old State) State {
	if old.Like != "" && (v.Like == "" || v.LegacyLike) {
		v.LegacyLike = true
		v.ManualUnlike = v.ManualUnlike || old.ManualUnlike || old.Like == "unliked"
		switch {
		case old.Like == "uncertain" || v.Like == "uncertain":
			v.Like = "uncertain"
		case v.ManualUnlike:
			v.Like = "unliked"
		default:
			v.Like = "liked"
		}
	}
	if old.Reply != "" && (v.Reply == "" || v.LegacyReply) {
		v.LegacyReply = true
		if v.Reply == "uncertain" || old.Reply == "uncertain" || v.ReplyID != "" && v.ReplyID != old.ReplyID {
			v.Reply, v.ReplyID = "uncertain", ""
		} else {
			v.Reply, v.ReplyID = "accepted", old.ReplyID
		}
	}
	return v
}

// MergeArchive recomputes the preview under the same account lock as a
// live write. Bind confirmation to source, grants and destination revisions.
func (s *Store) MergeArchive(ctx context.Context, account, scope string, a Archive, confirm bool, version string, guard func() error) (Report, error) {
	var out Report
	if s == nil || account == "" || scope == "" || confirm != (version != "") {
		return out, ErrStorage
	}
	if err := guard(); err != nil {
		return out, err
	}
	label := sha256.Sum256([]byte(account))
	out = Report{Account: fmt.Sprintf("%x", label[:6]), Unverified: a.Unverified, Unreadable: a.Unreadable, Orphans: a.Orphans, PartialCatalog: a.PartialCatalog}
	works := slices.Sorted(maps.Keys(a.Works))
	if len(works) == 0 {
		if confirm {
			return Report{}, errors.New("历史记录已变化，请重新核对")
		}
		return out, nil
	}
	lock, e := s.Acquire(account, works[0])
	if e != nil {
		return Report{}, e
	}
	defer lock.Close()
	// Include even retained rows in the fingerprint. An intervening manual
	// action on a target must invalidate the previous confirmation.
	digest := sha256.New()
	enc := json.NewEncoder(digest)
	if enc.Encode([]string{account, scope}) != nil || enc.Encode(a) != nil {
		return Report{}, ErrStorage
	}
	updates := map[string]History{}
	for _, work := range works {
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		existing, e := s.Read(account, work)
		if e != nil || enc.Encode(existing) != nil {
			return Report{}, ErrStorage
		}
		for id, old := range a.Works[work] {
			v := existing[id]
			next := mergeOld(v, old)
			if next.Like == "uncertain" || next.Reply == "uncertain" {
				out.Pending++
			}
			if v == next {
				out.Preserved++
				continue
			}
			if updates[work] == nil {
				updates[work] = History{}
			}
			updates[work][id] = next
			out.Changed++
		}
	}
	out.Version = fmt.Sprintf("%x", digest.Sum(nil))
	if !confirm {
		return out, guard()
	}
	if version != out.Version {
		return Report{}, errors.New("账号、授权或互动记录已变化，请重新核对")
	}
	done := 0
	for _, work := range works {
		if len(updates[work]) == 0 {
			continue
		}
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		if err := guard(); err != nil {
			return Report{}, err
		}
		// One atomic replacement per work. Never replace untouched comments.
		batch, e := s.open(account, work, false)
		if e == nil {
			for id, v := range updates[work] {
				v.Version = rand.Text()
				batch.records[id] = v
			}
			e = batch.save()
			batch.Close()
		}
		if e != nil {
			return Report{}, fmt.Errorf("已合并 %d 条评论，保存中断。请检查数据目录后重新核对", done)
		}
		done += len(updates[work])
	}
	return out, nil
}

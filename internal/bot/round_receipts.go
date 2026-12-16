package bot

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"

	"wechat-bot/internal/linuxnative"
)

// RoundReceipt is for the operator's activity dialog. Never serialize the
// submission key, source handle, message, media URL or the full native response.
type RoundReceipt struct {
	Ref          string `json:"ref"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	Job          string `json:"job,omitempty"`
	ServerID     string `json:"server_id,omitempty"`
	Previous     bool   `json:"previous,omitempty"`
	Paused       bool   `json:"paused,omitempty"`
	CanCheck     bool   `json:"can_check"`
	Parts        int    `json:"parts,omitempty"`
	Destination  string `json:"destination,omitempty"`
	Part         int    `json:"part,omitempty"`
	Total        int    `json:"total,omitempty"`
	intent       receiptCheck
	resumeOrigin string
}

func ReadRoundReceipts(dir, account, thread, trace string) ([]RoundReceipt, string, error) {
	if account == "" || thread == "" || trace == "" {
		return nil, "", errors.New("missing receipt identity")
	}
	rows := []RoundReceipt{}
	f, err := os.Open(filepath.Join(dir, "messages-v2.json"))
	if errors.Is(err, os.ErrNotExist) {
		return rows, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxDeliveryCheckpointBytes+1))
	if err != nil {
		return nil, "", err
	}
	var server string
	items, err := decodeEvidence(raw, account, nil, &server, true)
	if err != nil || server == "" {
		return nil, "", errors.New("invalid round receipt checkpoint")
	}
	for key, e := range items {
		s := e.Status
		if e.Trace != trace || s.ThreadID != thread || e.cross || (s.Kind != "text" && !receiptMediaKind(s.Kind)) {
			continue
		}
		intent := receiptCheck{Key: key, Thread: thread, Trace: trace, ID: s.ID, Kind: s.Kind, Parts: len(s.VoiceChunks)}
		if e.SourceID != "" {
			intent.SourceHash = messageHash(e.SourceID)
		}
		if e.previous != nil {
			intent = *e.previous
		}
		row := RoundReceipt{Ref: messageHash(key), Kind: s.Kind, Job: s.ID, Previous: e.previous != nil, Paused: e.paused || intent.Paused, Parts: intent.Parts, intent: intent, resumeOrigin: e.ResumeOriginID}
		row.project(s)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Ref < rows[j].Ref })
	return rows, server, nil
}

// CrossRoundReceipt takes the validated batch part from the origin journal.
// Neither its media descriptor nor its native key is returned to the dialog.
func CrossRoundReceipt(part MediaSeed, stored linuxnative.ToolStatus, index, total int) RoundReceipt {
	intent := receiptCheck{Key: part.Key, Thread: part.Input.Thread, Trace: part.Trace, ID: part.JobID, Kind: part.Media.Kind, Parts: len(stored.VoiceChunks)}
	if part.SourceID != "" {
		intent.SourceHash = messageHash(part.SourceID)
	}
	if intent.ID == "" {
		intent.ID = stored.ID
	}
	row := RoundReceipt{Ref: messageHash("cross\x00" + part.Trace + "\x00" + part.Key + "\x00" + intent.SourceHash), Kind: intent.Kind, Job: intent.ID, Parts: intent.Parts,
		Destination: intent.Thread, Part: index, Total: total, intent: intent}
	row.project(stored)
	return row
}

func (r *RoundReceipt) project(s linuxnative.ToolStatus) {
	r.Parts = max(r.Parts, len(s.VoiceChunks))
	r.State, r.CanCheck, r.ServerID = "unconfirmed", true, ""
	switch {
	case s.State == "prepared" && s.ID == "":
		r.State, r.CanCheck = "prepared", false
	case r.Kind != "text" && r.intent.SourceHash == "":
		r.State, r.CanCheck = "missing_source", false
	case mediaStatusConfirmed(s, r.Kind) && len(s.VoiceChunks) >= r.Parts:
		r.State, r.ServerID, r.CanCheck = "accepted", s.ServerID, false
	case s.State == "failed" || s.State == "cancelled" || s.State == "rejected":
		r.State, r.CanCheck = s.State, false
	case s.State == "queued" || s.State == "submitting" || s.State == "running" || s.State == "pending":
		r.State = "pending"
	}
}

// Check resolves only the intent in this checkpoint. This is a read-only
// observation, never a worker transition, cancel, resume or model invocation.
func (r RoundReceipt) Check(ctx context.Context, reader receiptReader, account string) RoundReceipt {
	if !r.CanCheck || r.intent.Key == "" {
		return r
	}
	s, ok := r.intent.lookup(ctx, reader, account)
	if !ok || r.resumeOrigin != "" && s.ID == r.resumeOrigin {
		r.State = "unconfirmed"
		return r
	}
	r.Job = s.ID
	r.project(s)
	return r
}

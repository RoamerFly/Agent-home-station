package bot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"wechat-bot/internal/linuxnative"
)

// DeliveryEvidence is a read-only projection of the last atomic worker
// checkpoint. It excludes message content and cannot schedule or recover work.
type DeliveryEvidence struct {
	Trace, SourceID string
	ResumedFrom     string
	ResumeOriginID  string
	Status          linuxnative.ToolStatus
	StrictSource    bool
	previous        *receiptCheck
	paused, cross   bool
}

const MaxDeliveryCheckpointBytes = 24 << 20

// Version 2 adds checkpointed resume-only intents. Older workers reject it,
// rather than treating an unfamiliar resume state as an ordinary full send.
func SupportedDeliveryCheckpointVersion(version int) bool { return version == 1 || version == 2 }

// DeliveryEvidencePage contains only checkpoint metadata, never draft text or
// media paths. Reading it cannot wake the worker or query a native send task.
type DeliveryEvidencePage struct {
	Keys                []string
	Records             map[string]DeliveryEvidence
	NextAfter, Snapshot string
	ServerID            string
}

func ReadDeliveryEvidencePage(dir, account, after string, limit int) (DeliveryEvidencePage, error) {
	page := DeliveryEvidencePage{Keys: []string{}, Records: map[string]DeliveryEvidence{}}
	if limit < 1 {
		return page, errors.New("delivery page size must be positive")
	}
	f, err := os.Open(filepath.Join(dir, "messages-v2.json"))
	if errors.Is(err, os.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	defer f.Close()
	return ReadDeliveryEvidencePageFrom(f, account, after, limit)
}

// ReadDeliveryEvidencePageFrom projects a checkpoint opened by the caller.
func ReadDeliveryEvidencePageFrom(r io.Reader, account, after string, limit int) (DeliveryEvidencePage, error) {
	page := DeliveryEvidencePage{Keys: []string{}, Records: map[string]DeliveryEvidence{}}
	if limit < 1 {
		return page, errors.New("delivery page size must be positive")
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxDeliveryCheckpointBytes+1))
	if err != nil {
		return page, err
	}
	rows, err := decodeDeliveryEvidence(raw, account, nil, &page.ServerID)
	if err != nil {
		return page, err
	}
	page.Snapshot = fmt.Sprintf("%x", sha256.Sum256(raw))
	for key := range rows {
		if key > after {
			page.Keys = append(page.Keys, key)
		}
	}
	sort.Strings(page.Keys)
	if len(page.Keys) > limit {
		page.Keys = page.Keys[:limit]
		page.NextAfter = page.Keys[len(page.Keys)-1]
	}
	for _, key := range page.Keys {
		page.Records[key] = rows[key]
	}
	return page, nil
}

type deliveryCheckpointIdentity struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Trace string `json:"trace"`
	State string `json:"state"`
	Input struct {
		Account string `json:"account"`
		Thread  string `json:"thread"`
	} `json:"input"`
}

func ReadDeliveryEvidence(dir, account string, keys []string) (map[string]DeliveryEvidence, error) {
	out := make(map[string]DeliveryEvidence, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	f, err := os.Open(filepath.Join(dir, "messages-v2.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadDeliveryEvidenceFrom(f, account, keys)
}

// ReadDeliveryEvidenceFrom projects selected keys from an already opened checkpoint.
func ReadDeliveryEvidenceFrom(r io.Reader, account string, keys []string) (map[string]DeliveryEvidence, error) {
	if len(keys) == 0 {
		return map[string]DeliveryEvidence{}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxDeliveryCheckpointBytes+1))
	if err != nil {
		return nil, err
	}
	return decodeDeliveryEvidence(raw, account, keys, nil)
}

// LegacyDeliveryEvidence projects a stopped queue without installing any
// replayable state. The account must match both the queue and its optional
// cursor checkpoint. Its server ID is retained as historical provenance.
func LegacyDeliveryEvidence(raw, cursor []byte, account string) (server string, records map[string]DeliveryEvidence, err error) {
	if len(raw) == 0 && len(cursor) == 0 {
		return "", nil, nil
	}
	var head struct {
		Version int
		Server  string
		Account string
	}
	if len(raw) > 0 && (len(raw) > MaxDeliveryCheckpointBytes || json.Unmarshal(raw, &head) != nil || !SupportedDeliveryCheckpointVersion(head.Version) || head.Server == "" || head.Account != account) {
		return "", nil, errors.New("legacy queue identity mismatch")
	}
	if len(cursor) > 0 {
		var c checkpoint
		if len(cursor) > 128<<10 || json.Unmarshal(cursor, &c) != nil || c.Version != 1 || c.ServerID == "" || c.Account != account || head.Server != "" && head.Server != c.ServerID {
			return "", nil, errors.New("legacy cursor identity mismatch")
		}
		head.Server = c.ServerID
	}
	if len(raw) == 0 {
		return head.Server, nil, nil
	}
	items, err := decodeDeliveryEvidence(raw, account, nil, nil)
	return head.Server, items, err
}

func decodeDeliveryEvidence(raw []byte, account string, keys []string, server *string) (map[string]DeliveryEvidence, error) {
	return decodeEvidence(raw, account, keys, server, false)
}

func decodeEvidence(raw []byte, account string, keys []string, server *string, includeManual bool) (map[string]DeliveryEvidence, error) {
	out := make(map[string]DeliveryEvidence, len(keys))
	var snapshot struct {
		ReceiptChecks []receiptCheck `json:"receipt_checks"`
		Version       int            `json:"version"`
		Account       string         `json:"account"`
		Server        string         `json:"server"`
		Deliveries    []*struct {
			deliveryCheckpointIdentity
			Thread        string   `json:"thread"`
			Reason        string   `json:"reason"`
			ServerID      string   `json:"server_id"`
			Cancelled     bool     `json:"cancelled"`
			SubmittedText string   `json:"submitted_text"`
			PreviousKeys  []string `json:"previous_keys"`
		} `json:"deliveries"`
		Media []*struct {
			deliveryCheckpointIdentity
			Kind           string                 `json:"kind"`
			Reason         string                 `json:"reason"`
			SourceID       string                 `json:"source_id"`
			Paused         bool                   `json:"paused"`
			CrossTask      string                 `json:"cross_task"`
			CrossRequester string                 `json:"cross_requester"`
			DeferredSource bool                   `json:"deferred_source"`
			ResumedFrom    string                 `json:"resumed_from"`
			ResumeOriginID string                 `json:"resume_origin_id"`
			UserCancelled  bool                   `json:"user_cancelled"`
			Status         linuxnative.ToolStatus `json:"status"`
		} `json:"media"`
	}
	if len(raw) > MaxDeliveryCheckpointBytes || json.Unmarshal(raw, &snapshot) != nil || !SupportedDeliveryCheckpointVersion(snapshot.Version) || snapshot.Account != account || len(snapshot.Deliveries) > 3000 || len(snapshot.Media) > 1000 {
		return nil, errors.New("invalid delivery checkpoint identity")
	}
	if server != nil {
		*server = snapshot.Server
	}
	wanted := make(map[string]bool, len(keys))
	for _, key := range keys {
		wanted[key] = true
	}
	hasKey := func(key string) bool { return key != "" && (keys == nil || wanted[key]) }
	add := func(key string, row DeliveryEvidence) error {
		if _, duplicate := out[key]; duplicate || row.Status.ThreadID == "" {
			return errors.New("ambiguous delivery checkpoint identity")
		}
		out[key] = row
		return nil
	}
	for _, r := range snapshot.ReceiptChecks {
		// Manual-only references have no reusable source handle. Never route
		// them to general-purpose delivery or recovery callers.
		if !hasKey(r.Key) || r.Manual && !includeManual {
			continue
		}
		status := linuxnative.ToolStatus{Kind: r.kind(), ID: r.ID, ThreadID: r.Thread, State: r.State, ServerID: r.ServerID, CancelRequested: r.Cancelled}
		if status.Kind == "voice" && status.State == "accepted" {
			for i, id := range r.PartIDs {
				status.VoiceChunks = append(status.VoiceChunks, linuxnative.VoiceChunkStatus{Index: r.FirstPart + i, ServerID: id, State: "accepted", HasReceipt: id != ""})
			}
			if len(r.PartIDs) != r.Parts || !mediaStatusConfirmed(status, "voice") {
				return nil, errors.New("invalid voice receipt checkpoint")
			}
		}
		if err := add(r.Key, DeliveryEvidence{Trace: r.Trace, Status: status, previous: &r}); err != nil {
			return nil, err
		}
	}
	for _, d := range snapshot.Deliveries {
		if d == nil {
			continue
		}
		for _, key := range d.PreviousKeys {
			if hasKey(key) {
				if d.Input.Account != account || d.Input.Thread != d.Thread {
					return nil, errors.New("previous text delivery checkpoint scope mismatch")
				}
				if err := add(key, DeliveryEvidence{Trace: d.Trace, Status: linuxnative.ToolStatus{Kind: "text", ThreadID: d.Thread, State: "unknown", CancelRequested: d.Cancelled}}); err != nil {
					return nil, err
				}
			}
		}
		if !hasKey(d.Key) {
			continue
		}
		if d.Input.Account != account || d.Input.Thread != d.Thread {
			return nil, errors.New("text delivery checkpoint scope mismatch")
		}
		status := linuxnative.ToolStatus{Kind: "text", ID: d.ID, ThreadID: d.Thread, State: d.State, ServerID: d.ServerID, Reason: d.Reason, CancelRequested: d.Cancelled}
		if d.State == "accepted" && len(d.PreviousKeys) != 0 {
			// A late receipt from an earlier attempt can settle this delivery.
			// The checkpoint does not identify which key produced that receipt.
			status.ID, status.State, status.ServerID = "", "unknown", ""
		}
		if d.State == "prepared" && d.SubmittedText != "" {
			status.State = "unknown"
		}
		if d.Cancelled && d.State == "stopped" && d.ID == "" && d.SubmittedText == "" && len(d.PreviousKeys) == 0 {
			status.State = "cancelled"
		}
		if err := add(d.Key, DeliveryEvidence{Trace: d.Trace, Status: status}); err != nil {
			return nil, err
		}
	}
	for _, d := range snapshot.Media {
		if d == nil || !hasKey(d.Key) {
			continue
		}
		status := d.Status
		if d.Input.Account != account || (status.ThreadID != "" && status.ThreadID != d.Input.Thread) ||
			(status.SourceID != "" && status.SourceID != d.SourceID) || (status.ID != "" && status.ID != d.ID) {
			return nil, errors.New("media delivery checkpoint scope mismatch")
		}
		status.Kind, status.ID, status.ThreadID = d.Kind, d.ID, d.Input.Thread
		status.CancelRequested = status.CancelRequested || d.UserCancelled
		if status.State == "" {
			switch {
			case d.State == "prepared" || d.State == "resume_prepared":
				status.State = "prepared"
			case d.State == "stopped" && (d.DeferredSource && d.SourceID == "" || d.UserCancelled && d.Reason == "media_cancelled_before_native_submission"):
				status.State = "cancelled"
			default:
				status.State = "unknown"
			}
		}
		if err := add(d.Key, DeliveryEvidence{Trace: d.Trace, paused: d.Paused, cross: d.CrossRequester != "" || d.CrossTask != "", SourceID: d.SourceID, Status: status, StrictSource: d.DeferredSource, ResumedFrom: d.ResumedFrom, ResumeOriginID: d.ResumeOriginID}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

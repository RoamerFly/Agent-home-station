// Package projecttask implements native project operations against explicitly
// supplied resources. No tool argument is interpreted as an ambient OS path.
package projecttask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/tooltask"
)

const ID = "project-development"

type parameters struct {
	Offset          int64  `json:"offset"`
	Length          *int64 `json:"length,omitempty"`
	PageBytes       *int64 `json:"page_bytes,omitempty"`
	TimeoutMS       *int64 `json:"timeout_ms,omitempty"`
	ResourceVersion string `json:"resource_version,omitempty"`
}

// ResolveDigest authorizes exactly the pre-opened input. The host provides a
// live grant check; neither the filename nor that check comes from the task.
func ResolveDigest(input *localinput.File, current func() bool, req tooltask.Request) (tooltask.Plan, error) {
	var p parameters
	if req.Tool != ID || req.Operation != "project.digest" || len(req.Resources) != 1 || req.Resources[0] != "input" ||
		input == nil || current == nil || !current() {
		return tooltask.Plan{}, tooltask.ErrDenied
	}
	if tooltask.Decode(req.Parameters, &p) != nil || p.Offset < 0 || p.Offset > input.Size ||
		p.PageBytes != nil && *p.PageBytes <= 0 ||
		p.TimeoutMS != nil && (*p.TimeoutMS <= 0 || *p.TimeoutMS > math.MaxInt64/int64(time.Millisecond)) {
		return tooltask.Plan{}, tooltask.ErrInvalid
	}
	if p.ResourceVersion != "" && p.ResourceVersion != input.Revision {
		return tooltask.Plan{}, tooltask.ErrChanged
	}
	p.ResourceVersion = input.Revision
	available := input.Size - p.Offset
	if p.Length == nil {
		p.Length = &available
	}
	if *p.Length < 0 || *p.Length > available {
		return tooltask.Plan{}, tooltask.ErrInvalid
	}
	raw, _ := json.Marshal(p)
	return tooltask.Plan{Authorization: input.Revision, Effective: raw, Check: current,
		Execute: func(ctx context.Context, check func(tooltask.Progress) error) tooltask.Outcome {
			return digestRange(ctx, input, p, check)
		}}, nil
}

func digestRange(ctx context.Context, input io.ReaderAt, p parameters, check func(tooltask.Progress) error) tooltask.Outcome {
	if p.TimeoutMS != nil {
		child, cancel := context.WithTimeout(ctx, time.Duration(*p.TimeoutMS)*time.Millisecond)
		defer cancel()
		ctx = child
	}
	total := *p.Length
	goal := total
	if p.PageBytes != nil && *p.PageBytes < goal {
		goal = *p.PageBytes
	}
	reader := io.NewSectionReader(input, p.Offset, goal)
	out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "bytes", Start: p.Offset, Total: total}}
	h := sha256.New()
	for {
		err := ctx.Err()
		if err == nil {
			err = check(out.Progress)
		}
		if err != nil {
			switch {
			case errors.Is(err, context.Canceled), errors.Is(err, tooltask.ErrCancelled):
				out.ErrorCode = "cancelled"
			case errors.Is(err, context.DeadlineExceeded):
				out.ErrorCode = "time_limit"
			case errors.Is(err, tooltask.ErrDenied):
				out.ErrorCode = "access_denied"
			default:
				out.ErrorCode = "checkpoint_failed"
			}
			break
		}
		if out.Progress.Processed == goal {
			break
		}
		// Internal I/O chunks do not change the explicit requested range.
		n, err := io.CopyN(h, reader, min(1<<20, goal-out.Progress.Processed))
		out.Progress.Processed += n
		if err != nil {
			out.ErrorCode = "input_read_failed"
			break
		}
	}
	done := out.Progress.Processed
	if done > 0 || out.ErrorCode == "" {
		out.Artifacts = []tooltask.Artifact{{Ref: "input", Bytes: done, SHA256: hex.EncodeToString(h.Sum(nil))}}
	}
	if done < total {
		remaining := total - done
		p.Offset += done
		p.Length = &remaining
		out.Continuation, _ = json.Marshal(p)
	}
	return out
}

// VerifyDigest checks the requested range, actual continuation and bytes in
// an independent caller before exposing the receipt as a completed operation.
func VerifyDigest(input *localinput.File, req tooltask.Request, r tooltask.Receipt) error {
	p := r.Progress
	if r.Operation != "project.digest" || r.ErrorCode != "" || p.Unit != "bytes" || p.Start < 0 || p.Start > input.Size ||
		p.Processed < 0 || p.Processed > p.Total || p.Total > input.Size-p.Start ||
		len(r.Artifacts) != 1 || r.Artifacts[0].Ref != "input" || r.Artifacts[0].Bytes != p.Processed {
		return tooltask.ErrInvalid
	}
	if req.Action == "submit" {
		plan, err := ResolveDigest(input, func() bool { return true }, req)
		if err != nil || !bytes.Equal(plan.Effective, r.Effective) {
			return tooltask.ErrInvalid
		}
	}
	var effective parameters
	if tooltask.Decode(r.Effective, &effective) != nil || effective.ResourceVersion != input.Revision ||
		effective.Offset != p.Start || effective.Length == nil || *effective.Length != p.Total {
		return tooltask.ErrChanged
	}
	goal := p.Total
	if effective.PageBytes != nil {
		goal = min(goal, *effective.PageBytes)
	}
	if p.Processed != goal {
		return tooltask.ErrInvalid
	}
	if goal < p.Total {
		effective.Offset += goal
		remaining := p.Total - goal
		effective.Length = &remaining
		expected, _ := json.Marshal(effective)
		if r.State != "partial" || !bytes.Equal(expected, r.Continuation) {
			return tooltask.ErrInvalid
		}
	} else if r.State != "completed" || len(r.Continuation) > 0 {
		return tooltask.ErrInvalid
	}
	check := sha256.New()
	n, err := io.Copy(check, io.NewSectionReader(input, p.Start, p.Processed))
	if err != nil || n != p.Processed || hex.EncodeToString(check.Sum(nil)) != r.Artifacts[0].SHA256 {
		return tooltask.ErrInvalid
	}
	return nil
}

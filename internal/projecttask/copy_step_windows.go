package projecttask

import (
	"encoding/json"

	"wechat-bot/internal/tooltask"
)

// CopyStep constructs one request from the host's persisted receipt. Callers
// choose a page budget, never a replacement path, source version or prefix.
func CopyStep(r tooltask.Receipt, action string, pageBytes *int64, pageEntries *int) (json.RawMessage, error) {
	var p, next changeSpec
	if r.State != "partial" || r.Operation != "server_copy" || r.CancelRequested ||
		tooltask.Decode(r.Effective, &p) != nil || tooltask.Decode(r.Continuation, &next) != nil ||
		action != "continue_copy" && action != "abort_copy" && action != "probe_copy" ||
		action != "continue_copy" && (pageBytes != nil || pageEntries != nil) {
		return nil, tooltask.ErrInvalid
	}
	u, v := p.transferSpec(), next.transferSpec()
	if u == nil || v == nil || u.Probe || u.Abort || v.Offset <= u.Offset || v.Offset != r.Progress.Processed || v.Total != r.Progress.Total {
		return nil, tooltask.ErrChanged
	}
	p.Bytes = 0
	if p.Batch != nil && next.Batch != nil && p.Directory != nil && pageBytes == nil && r.Progress.Unit == "entries" {
		p.Batch.Offset, p.Batch.Prefix = next.Batch.Offset, next.Batch.Prefix
		if sumJSON(p) != sumJSON(next) {
			return nil, tooltask.ErrChanged
		}
		if pageEntries != nil {
			p.Batch.PageEntries = *pageEntries
		}
		p.Batch.Probe, p.Batch.Abort = action == "probe_copy", action == "abort_copy"
		if !p.Batch.valid(p.Directory.Entries) {
			return nil, tooltask.ErrInvalid
		}
	} else if p.Transfer != nil && next.Transfer != nil && p.Directory == nil && pageEntries == nil && r.Progress.Unit == "bytes" {
		p.Transfer.Offset, p.Transfer.Prefix = next.Transfer.Offset, next.Transfer.Prefix
		if sumJSON(p) != sumJSON(next) {
			return nil, tooltask.ErrChanged
		}
		if pageBytes != nil {
			p.Transfer.PageBytes = *pageBytes
		}
		p.Transfer.Probe, p.Transfer.Abort = action == "probe_copy", action == "abort_copy"
		if !p.Transfer.valid() {
			return nil, tooltask.ErrInvalid
		}
	} else {
		return nil, tooltask.ErrInvalid
	}
	return json.Marshal(struct {
		Source    string        `json:"source"`
		Path      string        `json:"path"`
		Version   string        `json:"resource_version"`
		Expected  string        `json:"expected_sha256"`
		Directory *treeSpec     `json:"directory,omitempty"`
		Transfer  *copyTransfer `json:"transfer,omitempty"`
		Batch     *treeBatch    `json:"batch,omitempty"`
	}{p.Source, p.Path, p.ResourceVersion, p.Expected, p.Directory, p.Transfer, p.Batch})
}

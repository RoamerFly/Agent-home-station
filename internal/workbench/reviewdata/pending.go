package reviewdata

// PendingReceipt contains only local identifiers and unresolved operations.
// A receipt does not grant access to comment text or authorize a new write.
type PendingReceipt struct {
	Work   string `json:"work"`
	ID     string `json:"id"`
	Like   bool   `json:"like,omitempty"`
	Reply  bool   `json:"reply,omitempty"`
	Delete bool   `json:"delete,omitempty"`
}

func (p PendingReceipt) Unresolved() bool { return p.Like || p.Reply || p.Delete }

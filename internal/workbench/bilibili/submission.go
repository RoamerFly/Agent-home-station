package bilibili

type Submission struct {
	MID, Login, Work, AID    string
	ID, Root, Identity, Text string
}

type Outcome struct {
	State   string `json:"reply"`
	ReplyID string `json:"reply_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

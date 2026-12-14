package bilibili

const (
	Like   = "like"
	Unlike = "unlike"
)

type Submission struct {
	Manual                   bool
	Operation                string
	MID, Login, Work, AID    string
	ID, Root, Identity, Text string
}

type Outcome struct {
	State   string `json:"reply,omitempty"`
	ReplyID string `json:"reply_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

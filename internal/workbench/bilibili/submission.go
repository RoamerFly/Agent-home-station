package bilibili

import "strings"

// DynamicWork gives both processes the same key without mixing post IDs,
// video BVIDs or the platform's separate comment area ID.
func DynamicWork(id string) string {
	if !positiveID.MatchString(id) {
		return ""
	}
	return "dynamic-" + id
}

func DynamicID(work string) string {
	if id, ok := strings.CutPrefix(work, "dynamic-"); ok && positiveID.MatchString(id) {
		return id
	}
	return ""
}

const (
	Like   = "like"
	Unlike = "unlike"
)

type Submission struct {
	AreaType                 string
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

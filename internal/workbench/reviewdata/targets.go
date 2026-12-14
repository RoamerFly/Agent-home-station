// Package reviewdata describes local, immutable creator comment inputs.
package reviewdata

// ReviewSet is an immutable local input for one work. Missing author IDs in
// older browser snapshots cannot establish that a target is eligible.
type ReviewSet struct {
	Snapshot                             string
	Targets                              map[string]ReviewTarget
	Checked, CatalogAt, NoteAt, DetailAt int64
	Note, NoteVersion, AID, AreaType     string
	Title, Description                   string
	Items                                []ReviewTarget
	Reactions                            []ReactionTarget
	Unknown                              int
}

type ReactionTarget struct {
	ReviewTarget
	Liked, Own bool
}

type ReviewTarget struct {
	Pictures     int    `json:"pictures,omitempty"`
	Missing      bool   `json:"missing,omitempty"`
	Keys         string `json:"-"`
	RootPictures int    `json:"-"`
	Observation  string `json:"observation,omitempty"`
	Created      int64  `json:"created,omitempty"`
	ID           string `json:"id"`
	Root         string `json:"root"`
	Author       string `json:"author"`
	Text         string `json:"text"`
	RootText     string `json:"-"`
	Identity     string `json:"identity"`
}

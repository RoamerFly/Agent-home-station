// Package componentrefs stores references to owner-selected standalone
// programs. Neither a reference nor an enabled state is an execution grant.
package componentrefs

type Entry struct {
	Directory string `json:"directory,omitempty"`
	Manifest  string `json:"manifest_sha256,omitempty"`
	Python    string `json:"python_manifest_sha256,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
}
type Entries map[string]Entry

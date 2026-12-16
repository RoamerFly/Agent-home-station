// Package starters exposes the station's approved graphs to the portable tool.
package starters

import "embed"

//go:embed registry.json image/*.json video/*.json
var Files embed.FS

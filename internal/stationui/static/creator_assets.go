// Package creatorassets embeds only the existing creator workbench assets.
// Both the local station and the standalone EXE use these exact source files.
package creatorassets

import "embed"

//go:embed creator-workbench.html creator-workbench.css creator-workbench.js creator-workbench-account.js creator-workbench-generation.js creator-workbench-cleanup.js creator-workbench-player.js publication-review.* whale-girl-cutout.webp
var Files embed.FS

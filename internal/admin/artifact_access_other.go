//go:build !windows

package admin

import "os"

// Non-Windows retains the existing rooted regular-file checks.
func artifactSingleLink(*os.File) bool { return true }

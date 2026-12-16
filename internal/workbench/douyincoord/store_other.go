//go:build !windows

package douyincoord

// The independent desktop and its protected store are Windows-only.
func New(string) *Store { return nil }

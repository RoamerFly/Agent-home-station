//go:build !windows

package desktop

func AppWindow(string, bool) bool { return false }

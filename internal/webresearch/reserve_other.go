//go:build !windows

package webresearch

func reserveBrowser() (func(), bool) { return func() {}, true }

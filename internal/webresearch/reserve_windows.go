package webresearch

import "golang.org/x/sys/windows"

// A session-local handle also accounts for independent CLI and workstation processes.
// The kernel drops the reservation when the process exits, even after a crash.
func reserveBrowser() (func(), bool) {
	name, _ := windows.UTF16PtrFromString(`Local\AgentHomeStationPublicWebRenderer`)
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, false
	}
	return func() { _ = windows.CloseHandle(h) }, true
}

//go:build windows

package station

// Windows has no authenticated loopback sockets.  We therefore query the OS
// TCP owner table and require the listener PID to be the exact process started
// by pluginruntime before talking to the local ComfyUI HTTP server.

import (
	"errors"
	"syscall"

	"wechat-bot/internal/comfyui"
)

var (
	errLocalComfyNoListener = comfyui.ErrNoListener
	errLocalComfyWrongOwner = errors.New("station_comfyui_listener_owner_invalid")
)

const localComfyTCPStateListening = 2

type localComfyTCPRowOwnerPID = comfyui.ListenerRow

func localComfyListenerOwner(port, expectedPID int) error {
	return localIPv4ListenerOwner(port, expectedPID, false)
}

// OBS WebSocket binds a wildcard IPv4 listener; requests still use loopback
// with authentication and must belong to the exact managed OBS process.
func localOBSListenerOwner(port, expectedPID int) error {
	return localIPv4ListenerOwner(port, expectedPID, true)
}

func localIPv4ListenerOwner(port, expectedPID int, allowWildcard bool) error {
	if port < 1 || port > 65535 || expectedPID <= 0 {
		return errLocalComfyWrongOwner
	}
	rows, err := comfyui.IPv4Listeners()
	if err != nil {
		return err
	}
	return verifyLocalIPv4ListenerRows(rows, port, expectedPID, allowWildcard)
}

func verifyLocalIPv4ListenerRows(rows []localComfyTCPRowOwnerPID, port, expectedPID int, allowWildcard bool) error {
	for _, row := range rows {
		if row.State != localComfyTCPStateListening || (row.LocalAddr != 0x0100007f && !(allowWildcard && row.LocalAddr == 0)) || int(syscall.Ntohs(uint16(row.LocalPort))) != port {
			continue
		}
		if int(row.OwnerPID) != expectedPID {
			return errLocalComfyWrongOwner
		}
		return nil
	}
	return errLocalComfyNoListener
}

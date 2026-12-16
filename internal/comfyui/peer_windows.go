package comfyui

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	localComfyIPHelper    = windows.NewLazySystemDLL("iphlpapi.dll")
	localComfyExtendedTCP = localComfyIPHelper.NewProc("GetExtendedTcpTable")
	ErrNoListener         = errors.New("station_comfyui_listener_missing")
)

const (
	localComfyAFInet           = 2
	localComfyTCPTableOwnerPID = 3
)

type ListenerRow struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwnerPID   uint32
}

func IPv4Listeners() ([]ListenerRow, error) {
	var size uint32
	r1, _, _ := localComfyExtendedTCP.Call(0, uintptr(unsafe.Pointer(&size)), 0, localComfyAFInet, localComfyTCPTableOwnerPID, 0)
	if syscall.Errno(r1) != windows.ERROR_INSUFFICIENT_BUFFER || size < 4 {
		return nil, ErrNoListener
	}
	buffer := make([]byte, size)
	r1, _, callErr := localComfyExtendedTCP.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)), 0, localComfyAFInet, localComfyTCPTableOwnerPID, 0)
	if r1 != 0 {
		return nil, callErr
	}
	count := *(*uint32)(unsafe.Pointer(&buffer[0]))
	rowSize := int(unsafe.Sizeof(ListenerRow{}))
	if count == 0 || count > uint32((len(buffer)-4)/rowSize) {
		return nil, ErrNoListener
	}
	rows := unsafe.Slice((*ListenerRow)(unsafe.Pointer(&buffer[4])), count)

	return rows, nil
}

// Listener identifies the process selected by the owner, including creation
// time so a future listener with a recycled PID cannot inherit its jobs.
type Listener struct {
	Port    uint16
	PID     uint32
	Created uint64
}

func LocalListener(port uint16) (Listener, error) {
	rows, err := IPv4Listeners()
	if err != nil {
		return Listener{}, err
	}
	var pid uint32
	for _, r := range rows {
		if r.State != 2 || syscall.Ntohs(uint16(r.LocalPort)) != port {
			continue
		}
		if r.LocalAddr != 0x0100007f || pid != 0 {
			return Listener{}, ErrNoListener
		}
		pid = r.OwnerPID
	}
	if pid == 0 {
		return Listener{}, ErrNoListener
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Listener{}, err
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return Listener{}, err
	}
	return Listener{port, pid, uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)}, nil
}
func (l Listener) Verify() error {
	now, err := LocalListener(l.Port)
	if err != nil || now != l {
		return ErrNoListener
	}
	return nil
}

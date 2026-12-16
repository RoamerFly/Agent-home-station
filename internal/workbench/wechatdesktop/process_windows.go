package wechatdesktop

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The suspended child joins our private kill-on-close job before it can
// open a listener. No handles or credentials are inherited from the host.
type child struct {
	job, process windows.Handle
	pid          uint32
}

func launchNative(bin, data, addr string) (*child, error) {
	exe := filepath.Join(bin, "wx.exe")
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, "--json", "--server-config", filepath.Join(data, "native-server.toml"), "--data-dir", data, "--listen", addr, "serve"}))
	if err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	cwd, err := windows.UTF16PtrFromString(bin)
	if err != nil {
		return nil, err
	}
	system := os.Getenv("SystemRoot")
	env := utf16.Encode([]rune(strings.Join([]string{
		"APPDATA=" + data, "LOCALAPPDATA=" + data,
		"PATH=" + filepath.Join(system, "System32"), "SystemRoot=" + system,
		"TEMP=" + bin, "TMP=" + bin, "USERPROFILE=" + data, "WINDIR=" + system,
	}, "\x00") + "\x00\x00"))
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW)
	if err = windows.CreateProcess(path, command, nil, nil, false, flags, &env[0], cwd, &si, &pi); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	if err = windows.AssignProcessToJobObject(job, pi.Process); err == nil {
		_, err = windows.ResumeThread(pi.Thread)
	}
	if err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(job)
		return nil, err
	}
	return &child{job, pi.Process, pi.ProcessId}, nil
}

func (c *child) alive() bool {
	state, err := windows.WaitForSingleObject(c.process, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}

func (c *child) wait() error {
	state, err := windows.WaitForSingleObject(c.process, 15000)
	var code uint32
	if err != nil || state != windows.WAIT_OBJECT_0 || windows.GetExitCodeProcess(c.process, &code) != nil || code != 0 {
		return errors.New("微信原生服务未正常退出")
	}
	return nil
}

func (c *child) close() {
	windows.CloseHandle(c.job)
	windows.WaitForSingleObject(c.process, 5000)
	windows.CloseHandle(c.process)
}

var tcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
var errPeer = errors.New("微信原生连接不属于当前工作台")

// Check the connected server socket, not just the requested port. The
// child process handle stays open until the manager has drained.
func (c *child) verifyPeer(conn net.Conn) error {
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	remote, valid := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !valid || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) || !remote.IP.Equal(local.IP) {
		return errPeer
	}
	const ownerPIDAll = 5
	type row struct{ state, addr, port, peer, peerPort, pid uint32 }
	var size uint32
	var buf []byte
	for i := 0; i < 4; i++ {
		var ptr uintptr
		if len(buf) > 0 {
			ptr = uintptr(unsafe.Pointer(&buf[0]))
		}
		result, _, _ := tcpTable.Call(ptr, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, ownerPIDAll, 0)
		if syscall.Errno(result) == windows.ERROR_INSUFFICIENT_BUFFER && size >= 4 {
			buf = make([]byte, size)
			continue
		}
		if result != 0 || len(buf) < 4 {
			return errPeer
		}
		count := int(*(*uint32)(unsafe.Pointer(&buf[0])))
		if count == 0 || count > (len(buf)-4)/int(unsafe.Sizeof(row{})) {
			return errPeer
		}
		for _, r := range unsafe.Slice((*row)(unsafe.Pointer(&buf[4])), count) {
			if r.state == 5 && r.addr == 0x0100007f && r.peer == r.addr && int(syscall.Ntohs(uint16(r.port))) == remote.Port && int(syscall.Ntohs(uint16(r.peerPort))) == local.Port && r.pid == c.pid && c.alive() {
				return nil
			}
		}
		return errPeer
	}
	return errPeer
}

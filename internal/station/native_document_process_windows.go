package station

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The launcher starts Python, which can start a renderer and Tesseract.
// Assign the suspended launcher before letting any child read the input.
func runDocumentProcess(cmd *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED}
	var mu sync.Mutex
	stopped := false
	cmd.Cancel = func() error {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		return windows.TerminateJobObject(job, 1)
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	mu.Lock()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		if err == nil && !stopped {
			status, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess").Call(uintptr(process))
			if status != 0 {
				err = errDirectoryDenied
			}
		}
		windows.CloseHandle(process)
	}
	if err != nil || stopped {
		_ = cmd.Process.Kill()
	}
	mu.Unlock()
	return cmd.Wait()
}

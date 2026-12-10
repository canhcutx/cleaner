//go:build windows

package jobs

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const processStillActive uint32 = 259

// winJobObject wraps a Win32 Job Object configured with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
// so all assigned child and grandchild processes terminate when the job is closed.
type winJobObject struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

func newKillOnCloseJobObject() (*winJobObject, error) {
	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObjectW: %w", err)
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE

	ret, err := windows.SetInformationJobObject(
		handle,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if ret == 0 || err != nil {
		_ = windows.CloseHandle(handle)
		if err != nil {
			return nil, fmt.Errorf("SetInformationJobObject: %w", err)
		}
		return nil, errors.New("SetInformationJobObject failed")
	}

	return &winJobObject{handle: handle}, nil
}

// AssignProcess attaches the process identified by pid to the Win32 Job Object.
// If the process has already exited before assignment, AssignProcess returns nil.
func (j *winJobObject) AssignProcess(pid int) error {
	if j == nil || pid <= 0 {
		return nil
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return errors.New("job object is already closed")
	}

	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		uint32(pid),
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil
		}
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(procHandle)

	if err := windows.AssignProcessToJobObject(j.handle, procHandle); err != nil {
		var exitCode uint32
		if codeErr := windows.GetExitCodeProcess(procHandle, &exitCode); codeErr == nil && exitCode != processStillActive {
			return nil
		}
		return fmt.Errorf("AssignProcessToJobObject(%d): %w", pid, err)
	}
	return nil
}

// TerminateAndClose terminates all processes in the Job Object and closes the handle.
func (j *winJobObject) TerminateAndClose(exitCode uint32) error {
	if j == nil {
		return nil
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}

	j.closed = true
	handle := j.handle
	j.handle = 0

	termErr := windows.TerminateJobObject(handle, exitCode)
	closeErr := windows.CloseHandle(handle)
	return errors.Join(termErr, closeErr)
}

// Close closes the Job Object handle, triggering JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE.
func (j *winJobObject) Close() error {
	if j == nil {
		return nil
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}

	j.closed = true
	handle := j.handle
	j.handle = 0
	return windows.CloseHandle(handle)
}

//go:build windows

package main

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	singleInstanceMutexName = `Local\MoleDesktop_SingleInstance`
	wakeWindowMessageName   = "MoleDesktop_WakeWindow"

	hwndBroadcast = uintptr(0xFFFF)
	asfwAny       = ^uintptr(0)
	msgfltAllow   = 1
)

var (
	modUser32                       = windows.NewLazySystemDLL("user32.dll")
	procRegisterWindowMessageW      = modUser32.NewProc("RegisterWindowMessageW")
	procPostMessageW                = modUser32.NewProc("PostMessageW")
	procAllowSetForegroundWindow    = modUser32.NewProc("AllowSetForegroundWindow")
	procChangeWindowMessageFilterEx = modUser32.NewProc("ChangeWindowMessageFilterEx")
)

// SingleInstanceGuard owns the named Windows mutex that prevents duplicate instances.
type SingleInstanceGuard struct {
	mu        sync.Mutex
	mutexName string
	handle    windows.Handle
}

// acquireSingleInstance attempts to create and hold mutexName, polling every 100ms up to waitTimeout.
func acquireSingleInstance(mutexName string, waitTimeout time.Duration) (*SingleInstanceGuard, bool, error) {
	deadline := time.Now().Add(waitTimeout)
	for {
		handle, acquired, err := createSingleInstanceMutex(mutexName)
		if err != nil {
			return nil, false, err
		}
		if acquired {
			return &SingleInstanceGuard{
				mutexName: mutexName,
				handle:    handle,
			}, true, nil
		}
		if waitTimeout <= 0 || !time.Now().Before(deadline) {
			return nil, false, nil
		}
		sleepDur := 100 * time.Millisecond
		if remaining := time.Until(deadline); remaining < sleepDur {
			sleepDur = remaining
		}
		if sleepDur > 0 {
			time.Sleep(sleepDur)
		}
	}
}

func createSingleInstanceMutex(mutexName string) (windows.Handle, bool, error) {
	namePtr, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return 0, false, fmt.Errorf("encode mutex name %q: %w", mutexName, err)
	}

	handle, err := windows.CreateMutex(nil, false, namePtr)
	if err == nil {
		return handle, true, nil
	}
	if handle != 0 {
		_ = windows.CloseHandle(handle)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("CreateMutex(%s): %w", mutexName, err)
}

// Release closes the underlying mutex handle so another instance (e.g. elevated UAC child) can acquire it.
func (g *SingleInstanceGuard) Release() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.handle != 0 {
		_ = windows.CloseHandle(g.handle)
		g.handle = 0
	}
}

// Reacquire attempts to regain ownership of the mutex (for example after UAC cancellation).
func (g *SingleInstanceGuard) Reacquire() (bool, error) {
	if g == nil {
		return false, errors.New("single-instance guard is nil")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.handle != 0 {
		return true, nil
	}
	handle, acquired, err := createSingleInstanceMutex(g.mutexName)
	if err != nil {
		return false, err
	}
	if !acquired {
		return false, nil
	}
	g.handle = handle
	return true, nil
}

func registerWindowMessage(name string) (uint32, error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	r, _, callErr := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(ptr)))
	if r == 0 {
		return 0, fmt.Errorf("RegisterWindowMessageW(%s): %w", name, callErr)
	}
	return uint32(r), nil
}

func registerWakeMessage() (uint32, error) {
	return registerWindowMessage(wakeWindowMessageName)
}

func broadcastWakeWindow(msgID uint32) error {
	if msgID == 0 {
		var err error
		msgID, err = registerWakeMessage()
		if err != nil {
			return err
		}
	}
	// Grant foreground-activation rights to the already-running instance before broadcasting.
	_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)
	r, _, err := procPostMessageW.Call(hwndBroadcast, uintptr(msgID), 0, 0)
	if r == 0 {
		return fmt.Errorf("PostMessageW(HWND_BROADCAST): %w", err)
	}
	return nil
}

func allowWakeMessageAcrossUIPI(hwnd uintptr, msgID uint32) {
	if hwnd == 0 || msgID == 0 {
		return
	}
	_, _, _ = procChangeWindowMessageFilterEx.Call(hwnd, uintptr(msgID), msgfltAllow, 0)
}

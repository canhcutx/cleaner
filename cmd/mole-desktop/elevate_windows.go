//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"mole-desktop/internal/config"
)

var procShellExecuteW = modShell32.NewProc("ShellExecuteW")

const seErrAccessDenied = 5

func isProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func shouldAutoElevate(isAdmin bool, flags LaunchFlags, settings config.DesktopSettings, mutexAcquired bool) bool {
	return mutexAcquired && !isAdmin && !flags.Minimized && !flags.Elevating && settings.AutoElevateOnManualLaunch
}

func relaunchAsAdmin(exePath, tab string) error {
	exe := strings.TrimSpace(exePath)
	if exe == "" {
		resolved, err := os.Executable()
		if err != nil || strings.TrimSpace(resolved) == "" {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		exe = resolved
	}
	exe = filepath.Clean(exe)
	workDir := filepath.Dir(exe)

	safeTab := normalizeTabSlug(tab)
	args := fmt.Sprintf("--elevating --tab=%s", safeTab)

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	exePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	argsPtr, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return err
	}

	r1, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(argsPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		uintptr(windows.SW_SHOWNORMAL),
	)
	if r1 > 32 {
		return nil
	}
	if callErr == windows.ERROR_CANCELLED {
		return fmt.Errorf("UAC elevation cancelled (error 1223): %w", callErr)
	}
	if r1 == seErrAccessDenied {
		return fmt.Errorf("UAC elevation cancelled or denied (error 1223): %w", windows.ERROR_CANCELLED)
	}
	if callErr != nil && callErr != windows.ERROR_SUCCESS {
		return fmt.Errorf("ShellExecuteW(runas) failed (code %d): %w", r1, callErr)
	}
	return fmt.Errorf("ShellExecuteW(runas) failed with code %d", r1)
}

//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"mole-desktop/internal/scheduler"
)

const (
	wmTrayCallback = 0x8000 + 101 // WM_APP + 101
	wmNull         = 0x0000

	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo = 0x00000001

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmNonotify    = 0x0080
	tpmReturnCmd   = 0x0100

	imageIcon      = 1
	idiApplication = 32512
	smCxSmIcon     = 49
	smCySmIcon     = 50
	lrDefaultColor = 0x0000
	lrLoadFromFile = 0x0010
	lrShared       = 0x8000

	trayIconUID = 1

	trayMenuOpen           = 1001
	trayMenuQuickClean     = 1002
	trayMenuScheduleToggle = 1003
	trayMenuExit           = 1004
)

var (
	modShell32              = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIconW    = modShell32.NewProc("Shell_NotifyIconW")
	procCreatePopupMenu     = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu      = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu         = modUser32.NewProc("DestroyMenu")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procLoadImageW          = modUser32.NewProc("LoadImageW")
	procLoadIconW           = modUser32.NewProc("LoadIconW")
	procDestroyIcon         = modUser32.NewProc("DestroyIcon")
	procGetSystemMetrics    = modUser32.NewProc("GetSystemMetrics")
)

type winPoint struct {
	X int32
	Y int32
}

type notifyIconDataW struct {
	CbSize            uint32
	HWnd              windows.Handle
	UID               uint32
	UFlags            uint32
	UCallbackMessage  uint32
	HIcon             windows.Handle
	SzTip             [128]uint16
	DwState           uint32
	DwStateMask       uint32
	SzInfo            [256]uint16
	UTimeoutOrVersion uint32
	SzInfoTitle       [64]uint16
	DwInfoFlags       uint32
	GuidItem          windows.GUID
	HBalloonIcon      windows.Handle
}

// TrayOptions configures callbacks for the User Mode Win32 System Tray icon.
type TrayOptions struct {
	HWND          uintptr
	AppRoot       string
	GetLanguage   func() string
	GetSchedule   func() scheduler.ScheduleStatus
	OnOpen        func()
	OnQuickClean  func()
	OnOpenTab     func(tab string)
	OnToggleSched func(pause bool)
	OnExit        func()
}

// SystemTray manages a pure-Go Win32 Shell_NotifyIconW icon and popup menu.
type SystemTray struct {
	mu       sync.Mutex
	hwnd     uintptr
	hIcon    windows.Handle
	ownsIcon bool
	added    bool
	removed  bool
	opts     TrayOptions
}

func newSystemTray(opts TrayOptions) (*SystemTray, error) {
	if opts.HWND == 0 {
		return nil, fmt.Errorf("tray requires a valid window handle")
	}

	hIcon, ownsIcon := loadAppIcon(opts.AppRoot, true)
	t := &SystemTray{
		hwnd:     opts.HWND,
		hIcon:    hIcon,
		ownsIcon: ownsIcon,
		opts:     opts,
	}
	err := t.addIcon()
	return t, err
}

// IsAdded reports whether the tray icon is currently registered with Explorer.
func (t *SystemTray) IsAdded() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.added && !t.removed
}

func (t *SystemTray) addIcon() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.removed || t.hwnd == 0 {
		t.added = false
		return nil
	}

	nid := notifyIconDataW{
		CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd:             windows.Handle(t.hwnd),
		UID:              trayIconUID,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            t.hIcon,
	}
	copyUTF16(nid.SzTip[:], "Mole Desktop")

	r, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r == 0 {
		t.added = false
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD): %w", err)
	}
	t.added = true
	return nil
}

// RestoreIcon re-registers the tray icon after Windows Explorer restarts (TaskbarCreated).
func (t *SystemTray) RestoreIcon() {
	if t == nil {
		return
	}
	_ = t.addIcon()
}

// ShowBalloon displays a Windows tray balloon/toast notification.
func (t *SystemTray) ShowBalloon(title, message string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.added || t.removed || t.hwnd == 0 {
		return
	}

	nid := notifyIconDataW{
		CbSize:      uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd:        windows.Handle(t.hwnd),
		UID:         trayIconUID,
		UFlags:      nifInfo,
		DwInfoFlags: niifInfo,
	}
	copyUTF16(nid.SzInfoTitle[:], title)
	copyUTF16(nid.SzInfo[:], message)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// Remove deletes the icon from the Windows notification area and frees owned icon resources.
func (t *SystemTray) Remove() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.removed {
		return
	}
	t.removed = true

	if t.added && t.hwnd != 0 {
		nid := notifyIconDataW{
			CbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
			HWnd:   windows.Handle(t.hwnd),
			UID:    trayIconUID,
		}
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	}
	t.added = false
	if t.ownsIcon && t.hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(t.hIcon))
		t.hIcon = 0
	}
}

// HandleMessage processes tray icon mouse callbacks on the UI thread.
func (t *SystemTray) HandleMessage(msg, wp, lp uintptr) bool {
	if t == nil || msg != wmTrayCallback {
		return false
	}
	switch uint32(lp) {
	case wmLButtonDblClk:
		if t.opts.OnOpen != nil {
			t.opts.OnOpen()
		}
	case wmRButtonUp, wmContextMenu:
		t.showContextMenu()
	}
	return true
}

func (t *SystemTray) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	lang := "vi"
	if t.opts.GetLanguage != nil {
		if l := strings.ToLower(strings.TrimSpace(t.opts.GetLanguage())); l == "en" {
			lang = "en"
		}
	}

	var st scheduler.ScheduleStatus
	if t.opts.GetSchedule != nil {
		st = t.opts.GetSchedule()
	}

	openLabel, quickLabel, schedLabel, exitLabel := formatTrayLabels(lang, st)

	appendMenuString(hMenu, mfString, trayMenuOpen, openLabel)
	appendMenuString(hMenu, mfString, trayMenuQuickClean, quickLabel)
	appendMenuString(hMenu, mfString, trayMenuScheduleToggle, schedLabel)
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendMenuString(hMenu, mfString, trayMenuExit, exitLabel)

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)

	cmdID, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmReturnCmd|tpmNonotify,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		t.hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(t.hwnd, wmNull, 0, 0)

	switch cmdID {
	case trayMenuOpen:
		if t.opts.OnOpen != nil {
			t.opts.OnOpen()
		}
	case trayMenuQuickClean:
		if t.opts.OnQuickClean != nil {
			t.opts.OnQuickClean()
		}
	case trayMenuScheduleToggle:
		if !st.Enabled {
			if t.opts.OnOpenTab != nil {
				t.opts.OnOpenTab("settings")
			}
		} else if t.opts.OnToggleSched != nil {
			t.opts.OnToggleSched(!st.Paused)
		}
	case trayMenuExit:
		if t.opts.OnExit != nil {
			t.opts.OnExit()
		}
	}
}

func formatTrayLabels(lang string, st scheduler.ScheduleStatus) (openLabel, quickLabel, schedLabel, exitLabel string) {
	isEN := strings.EqualFold(strings.TrimSpace(lang), "en")
	if isEN {
		openLabel = "Open Mole Desktop"
		quickLabel = "Quick Clean (Preview)"
		exitLabel = "Exit Mole Desktop"
		switch {
		case !st.Enabled:
			schedLabel = "Auto-Clean Schedule: Off (Settings)"
		case st.Paused:
			schedLabel = "Auto-Clean Schedule: Paused — Resume"
		default:
			if next := formatNextRunShort(st.NextRun); next != "" {
				schedLabel = fmt.Sprintf("Auto-Clean Schedule: %s — Pause", next)
			} else {
				schedLabel = "Auto-Clean Schedule: Active — Pause"
			}
		}
		return openLabel, quickLabel, schedLabel, exitLabel
	}

	openLabel = "Mở Mole Desktop"
	quickLabel = "Quét dọn nhanh (Xem trước)"
	exitLabel = "Thoát hoàn toàn"
	switch {
	case !st.Enabled:
		schedLabel = "Lịch tự động: Đang tắt (Mở Cài đặt)"
	case st.Paused:
		schedLabel = "Lịch tự động: Đang tạm dừng — Bật lại"
	default:
		if next := formatNextRunShort(st.NextRun); next != "" {
			schedLabel = fmt.Sprintf("Lịch tự động: %s — Tạm dừng", next)
		} else {
			schedLabel = "Lịch tự động: Đang bật — Tạm dừng"
		}
	}
	return openLabel, quickLabel, schedLabel, exitLabel
}

func formatNextRunShort(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return ""
	}
	localT := t.In(time.Local)
	now := time.Now().In(time.Local)
	if localT.Year() == now.Year() && localT.YearDay() == now.YearDay() {
		return localT.Format("15:04")
	}
	return localT.Format("02/01 15:04")
}

func appendMenuString(hMenu uintptr, flags uintptr, id uintptr, text string) {
	ptr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func copyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	encoded := utf16.Encode([]rune(s))
	limit := len(dst) - 1
	if len(encoded) > limit {
		encoded = encoded[:limit]
	}
	copy(dst, encoded)
	dst[len(encoded)] = 0
}

func loadAppIcon(appRoot string, small bool) (hIcon windows.Handle, owns bool) {
	var hInst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hInst)

	var cx, cy uintptr
	if small {
		cx, _, _ = procGetSystemMetrics.Call(smCxSmIcon)
		cy, _, _ = procGetSystemMetrics.Call(smCySmIcon)
	}

	// Prefer resource icon #1 embedded by go-winres.
	if hInst != 0 {
		r, _, _ := procLoadImageW.Call(uintptr(hInst), uintptr(1), imageIcon, cx, cy, lrDefaultColor|lrShared)
		if r != 0 {
			return windows.Handle(r), false
		}
	}

	// Dev-run fallback when building without .syso resources.
	candidates := []string{
		filepath.Join(appRoot, "app_icon.ico"),
		filepath.Join(appRoot, "cmd", "mole-desktop", "app_icon.ico"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			if ptr, err := windows.UTF16PtrFromString(candidate); err == nil {
				r, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(ptr)), imageIcon, cx, cy, lrLoadFromFile)
				if r != 0 {
					return windows.Handle(r), true
				}
			}
		}
	}

	r, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(r), false
}

//go:build windows

package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"mole-desktop/internal/api"
	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/mole"
	"mole-desktop/internal/scheduler"
	"mole-desktop/internal/security"
	"mole-desktop/internal/telemetry"
	"mole-desktop/internal/ui"
	"mole-desktop/internal/updater"
)

const (
	minWindowWidth  = 920
	minWindowHeight = 620

	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmGetMinMaxInfo   = 0x0024
	wmSetIcon         = 0x0080
	wmAppQuit         = 0x8000 + 102 // WM_APP + 102

	iconSmall = 0
	iconBig   = 1

	swHide    = 0
	swShow    = 5
	swRestore = 9

	gwlpWndProc = ^uintptr(3) // -4

	mbOK            = 0x00000000
	mbYesNo         = 0x00000004
	mbIconError     = 0x00000010
	mbIconWarning   = 0x00000030
	mbDefButton2    = 0x00000100
	mbSetForeground = 0x00010000
	idYes           = 6
)

var (
	procSetWindowLongPtrW    = modUser32.NewProc("SetWindowLongPtrW")
	procSetWindowLongW       = modUser32.NewProc("SetWindowLongW")
	procCallWindowProcW      = modUser32.NewProc("CallWindowProcW")
	procShowWindow           = modUser32.NewProc("ShowWindow")
	procIsIconic             = modUser32.NewProc("IsIconic")
	procIsWindowVisible      = modUser32.NewProc("IsWindowVisible")
	procBringWindowToTop     = modUser32.NewProc("BringWindowToTop")
	procSetFocus             = modUser32.NewProc("SetFocus")
	procDestroyWindow        = modUser32.NewProc("DestroyWindow")
	procSendMessageW         = modUser32.NewProc("SendMessageW")
	procPostQuitMessage      = modUser32.NewProc("PostQuitMessage")
)

var knownTabSlugs = map[string]struct{}{
	"status":            {},
	"clean":             {},
	"uninstall":         {},
	"analyze":           {},
	"optimize":          {},
	"purge":             {},
	"installer":         {},
	"whitelist":         {},
	"history":           {},
	"whitelist_history": {},
	"settings":          {},
}

// LaunchFlags represents parsed startup CLI flags for MoleDesktop.exe.
type LaunchFlags struct {
	Tab       string
	Minimized bool
	Elevating bool
}

func normalizeTabSlug(raw string) string {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := knownTabSlugs[slug]; ok {
		return slug
	}
	return "status"
}

func parseLaunchFlags(args []string) LaunchFlags {
	flags := LaunchFlags{Tab: "status"}
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--minimized" || arg == "-minimized":
			flags.Minimized = true
		case arg == "--elevating" || arg == "-elevating":
			flags.Elevating = true
		case strings.HasPrefix(arg, "--tab="):
			flags.Tab = normalizeTabSlug(strings.TrimPrefix(arg, "--tab="))
		case strings.HasPrefix(arg, "-tab="):
			flags.Tab = normalizeTabSlug(strings.TrimPrefix(arg, "-tab="))
		case arg == "--tab" || arg == "-tab":
			if i+1 < len(args) {
				i++
				flags.Tab = normalizeTabSlug(args[i])
			}
		}
	}
	return flags
}

func shouldMinimizeOnClose(isAdmin, minimizeSetting, trayAvailable bool) bool {
	if isAdmin || !trayAvailable {
		return false
	}
	return minimizeSetting
}

func formatIntegrityFailureMessage(report security.IntegrityReport, err error) string {
	var b strings.Builder
	b.WriteString("Kiểm tra toàn vẹn SHA-256 thất bại. Ứng dụng sẽ không khởi chạy để bảo vệ hệ thống.\n")
	b.WriteString("SHA-256 integrity verification failed. Mole Desktop will not run for your safety.\n")
	if len(report.Missing) > 0 {
		b.WriteString("\nThiếu tệp / Missing files:\n- ")
		b.WriteString(strings.Join(report.Missing, "\n- "))
	}
	if len(report.Mismatched) > 0 {
		b.WriteString("\n\nTệp bị thay đổi / Modified files:\n- ")
		b.WriteString(strings.Join(report.Mismatched, "\n- "))
	}
	if err != nil && len(report.Missing) == 0 && len(report.Mismatched) == 0 {
		b.WriteString("\n\nChi tiết / Details: ")
		b.WriteString(err.Error())
	}
	return b.String()
}

type winMinMaxInfo struct {
	ptReserved     winPoint
	ptMaxSize      winPoint
	ptMaxPosition  winPoint
	ptMinTrackSize winPoint
	ptMaxTrackSize winPoint
}

type desktopShell struct {
	isAdmin   bool
	paths     config.Paths
	settings  config.DesktopSettings
	exePath   string
	guard     *SingleInstanceGuard
	jobMgr    *jobs.Manager
	tracker   *telemetry.Tracker
	sched     *scheduler.Runner
	schedStop context.CancelFunc
	server    *api.Server
	tray      *SystemTray
	webview   webview2.WebView
	hwnd      uintptr

	origWndProc       uintptr
	wakeMsg           uint32
	taskbarCreatedMsg uint32

	elevating            atomic.Bool
	elevateFn            func(exePath, tab string) error
	wakeOtherFn          func() error
	quitFn               func(promptIfMutating bool)
	quitDelay            time.Duration
	shutdownOnce         sync.Once
	minimizeBalloonShown atomic.Bool
	fallbackIcon         windows.Handle
}

func main() {
	// Pin the main goroutine to a single OS thread for COM STA, WebView2, HWND subclassing, and GetMessageW.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	flags := parseLaunchFlags(os.Args[1:])
	isAdmin := isProcessElevated()

	waitTimeout := time.Duration(0)
	if flags.Elevating {
		waitTimeout = 5 * time.Second
	}

	guard, acquired, err := acquireSingleInstance(singleInstanceMutexName, waitTimeout)
	if err != nil {
		showMessageBox(0, "Mole Desktop", fmt.Sprintf("Không thể khởi tạo khóa đơn phiên / Failed to acquire single-instance lock:\n%v", err), mbOK|mbIconError|mbSetForeground)
		os.Exit(1)
	}
	if !acquired {
		if !flags.Elevating {
			_ = broadcastWakeWindow(0)
		}
		os.Exit(0)
	}
	defer guard.Release()

	exePath, exeErr := os.Executable()
	if exeErr != nil || strings.TrimSpace(exePath) == "" {
		exePath = os.Args[0]
	}
	exePath = filepath.Clean(exePath)

	paths := config.ResolvePaths("")
	verifier, verErr := security.NewVerifierFromEmbedded(paths.AppRoot)
	if verErr != nil {
		showMessageBox(0, "Mole Desktop — Integrity Error / Lỗi toàn vẹn", formatIntegrityFailureMessage(security.IntegrityReport{}, verErr), mbOK|mbIconError|mbSetForeground)
		os.Exit(1)
	}
	report, verifyErr := verifier.VerifyAll()
	if (!report.OK && !report.DevBypass) || (verifyErr != nil && !report.DevBypass) {
		showMessageBox(0, "Mole Desktop — Integrity Error / Lỗi toàn vẹn", formatIntegrityFailureMessage(report, verifyErr), mbOK|mbIconError|mbSetForeground)
		os.Exit(1)
	}

	settings, settingsErr := config.LoadSettings(paths.DesktopJSON)
	if settingsErr != nil {
		settings = config.DefaultSettings()
	}

	if shouldAutoElevate(isAdmin, flags, settings, acquired) {
		guard.Release()
		if err := relaunchAsAdmin(exePath, flags.Tab); err == nil {
			os.Exit(0)
		}
		reacquired, reqErr := guard.Reacquire()
		if reqErr != nil || !reacquired {
			_ = broadcastWakeWindow(0)
			os.Exit(0)
		}
	}

	buildInfo := config.GetBuildInfo()
	jobMgr := jobs.NewManager(verifier)
	moleSvc := mole.NewService(paths, verifier)
	tracker := telemetry.NewTracker(paths, settings)
	tracker.Record("app_start", "shell", 0, "")
	upd := updater.NewUpdater(paths, buildInfo)

	app := &desktopShell{
		isAdmin:  isAdmin,
		paths:    paths,
		settings: settings,
		exePath:  exePath,
		guard:    guard,
		jobMgr:   jobMgr,
		tracker:  tracker,
	}

	if !isAdmin {
		app.sched = scheduler.NewRunner(scheduler.Deps{
			Paths:     paths,
			Settings:  settings,
			IsAdmin:   false,
			Jobs:      jobMgr,
			Mole:      moleSvc,
			Telemetry: tracker,
			OnNotify: func(title, message string) {
				if app.tray != nil {
					app.tray.ShowBalloon(title, message)
				}
			},
		})
	}

	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if localAppData == "" {
		localAppData = filepath.Join(os.TempDir(), "MoleDesktop")
	}
	webViewSubDir := "WebView2"
	if isAdmin {
		webViewSubDir = "WebView2-Admin"
	}
	dataPath := filepath.Join(localAppData, "MoleDesktop", webViewSubDir)
	_ = os.MkdirAll(dataPath, 0o755)

	title := "Mole Desktop"
	if isAdmin {
		title = "Mole Desktop (Admin)"
	}

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     security.IsDevBuild(),
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  1180,
			Height: 760,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		showMissingWebView2Message()
		os.Exit(1)
	}
	app.webview = w
	app.hwnd = uintptr(w.Window())
	w.SetSize(minWindowWidth, minWindowHeight, webview2.HintMin)

	app.applyFallbackWindowIcon()

	if flags.Minimized && !isAdmin {
		showWindow(app.hwnd, swHide)
	}

	wakeMsg, _ := registerWakeMessage()
	app.wakeMsg = wakeMsg
	allowWakeMessageAcrossUIPI(app.hwnd, wakeMsg)
	app.taskbarCreatedMsg, _ = registerWindowMessage("TaskbarCreated")

	srv, err := api.NewServer(api.Deps{
		Paths:     paths,
		BuildInfo: buildInfo,
		IsAdmin:   isAdmin,
		Verifier:  verifier,
		Jobs:      jobMgr,
		Mole:      moleSvc,
		Telemetry: tracker,
		Updater:   upd,
		Scheduler: app.sched,
		UIAssets:  ui.Assets,
		RelaunchAdmin: func(tab string) error {
			return app.handleRelaunchAdmin(tab)
		},
		ExitApp: func() {
			app.postQuit(false)
		},
		SyncStartup: func(enabled bool) error {
			return scheduler.SetStartWithWindows(enabled, exePath)
		},
	})
	if err != nil {
		showMessageBox(app.hwnd, "Mole Desktop", fmt.Sprintf("Không thể khởi tạo máy chủ nội bộ / Failed to start local server:\n%v", err), mbOK|mbIconError|mbSetForeground)
		os.Exit(1)
	}
	app.server = srv

	baseURL, token, err := srv.Start()
	if err != nil {
		showMessageBox(app.hwnd, "Mole Desktop", fmt.Sprintf("Không thể lắng nghe cổng nội bộ / Failed to bind local listener:\n%v", err), mbOK|mbIconError|mbSetForeground)
		os.Exit(1)
	}

	if !isAdmin {
		tray, _ := newSystemTray(TrayOptions{
			HWND:    app.hwnd,
			AppRoot: paths.AppRoot,
			GetLanguage: func() string {
				return app.currentSettings().Language
			},
			GetSchedule: func() scheduler.ScheduleStatus {
				if app.sched == nil {
					return scheduler.ScheduleStatus{}
				}
				return app.sched.Status()
			},
			OnOpen: func() {
				restoreAndFocusWindow(app.hwnd)
			},
			OnQuickClean: func() {
				restoreAndFocusWindow(app.hwnd)
				w.Dispatch(func() {
					w.Eval("window.__moleNavigate && window.__moleNavigate('clean', 'dry-run')")
				})
			},
			OnOpenTab: func(tab string) {
				restoreAndFocusWindow(app.hwnd)
				safeTab := normalizeTabSlug(tab)
				w.Dispatch(func() {
					w.Eval(fmt.Sprintf("window.__moleNavigate && window.__moleNavigate('%s')", safeTab))
				})
			},
			OnToggleSched: func(pause bool) {
				if app.sched != nil {
					app.sched.SetPaused(pause)
				}
			},
			OnExit: func() {
				app.postQuit(true)
			},
		})
		app.tray = tray

		// Never leave the window trapped hidden on --minimized if Explorer's tray failed to accept the icon.
		if flags.Minimized && (app.tray == nil || !app.tray.IsAdded()) {
			showWindow(app.hwnd, swShow)
		}

		if app.sched != nil {
			schedCtx, schedCancel := context.WithCancel(context.Background())
			app.schedStop = schedCancel
			go app.sched.Start(schedCtx)
		}
	}

	cb := windows.NewCallback(app.wndProc)
	app.origWndProc = setWindowLongPtr(app.hwnd, gwlpWndProc, cb)

	startURL := fmt.Sprintf("%s/?token=%s&tab=%s", baseURL, url.QueryEscape(token), url.QueryEscape(flags.Tab))
	w.Navigate(startURL)
	w.Run()

	app.shutdown()
}

func (a *desktopShell) currentSettings() config.DesktopSettings {
	loaded, err := config.LoadSettings(a.paths.DesktopJSON)
	if err == nil {
		return loaded
	}
	return a.settings
}

func (a *desktopShell) handleRelaunchAdmin(tab string) error {
	if a.jobMgr != nil && a.jobMgr.ActiveMutating() != nil {
		return jobs.ErrMutatingJobActive
	}
	if !a.elevating.CompareAndSwap(false, true) {
		return api.ErrRelaunchInProgress
	}

	if a.guard != nil {
		a.guard.Release()
	}

	elevate := a.elevateFn
	if elevate == nil {
		elevate = relaunchAsAdmin
	}
	if err := elevate(a.exePath, tab); err != nil {
		reacquired := true
		var rErr error
		if a.guard != nil {
			reacquired, rErr = a.guard.Reacquire()
		}
		if rErr != nil || !reacquired {
			wake := a.wakeOtherFn
			if wake == nil {
				wake = func() error { return broadcastWakeWindow(0) }
			}
			_ = wake()
			// Another instance now owns the mutex; keep elevating=true while exiting cleanly.
			a.scheduleQuit(false)
			return err
		}
		a.elevating.Store(false)
		return err
	}

	// Keep a.elevating set to true once elevation succeeds so rapid calls cannot re-trigger
	// UAC during the 150ms shutdown window before postQuit terminates this process.
	a.scheduleQuit(false)
	return nil
}

func (a *desktopShell) scheduleQuit(promptIfMutating bool) {
	delay := a.quitDelay
	if delay <= 0 {
		delay = 150 * time.Millisecond
	}
	quit := a.quitFn
	if quit == nil {
		quit = a.postQuit
	}
	// Give the HTTP handler a brief moment to flush the 200 OK JSON response before exiting.
	time.AfterFunc(delay, func() {
		quit(promptIfMutating)
	})
}

func (a *desktopShell) postQuit(promptIfMutating bool) {
	if a.hwnd == 0 {
		return
	}
	var wp uintptr
	if promptIfMutating {
		wp = 1
	}
	_, _, _ = procPostMessageW.Call(a.hwnd, wmAppQuit, wp, 0)
}

func (a *desktopShell) wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	if a.wakeMsg != 0 && msg == uintptr(a.wakeMsg) {
		restoreAndFocusWindow(hwnd)
		return 0
	}
	if a.taskbarCreatedMsg != 0 && msg == uintptr(a.taskbarCreatedMsg) && a.tray != nil {
		a.tray.RestoreIcon()
		return 0
	}
	if a.tray != nil && a.tray.HandleMessage(msg, wp, lp) {
		return 0
	}

	switch msg {
	case wmGetMinMaxInfo:
		var ret uintptr
		if a.origWndProc != 0 {
			ret = callWindowProc(a.origWndProc, hwnd, msg, wp, lp)
		}
		if lp != 0 {
			mmi := (*winMinMaxInfo)(uintptrToPointer(lp))
			if mmi.ptMinTrackSize.X < minWindowWidth {
				mmi.ptMinTrackSize.X = minWindowWidth
			}
			if mmi.ptMinTrackSize.Y < minWindowHeight {
				mmi.ptMinTrackSize.Y = minWindowHeight
			}
		}
		return ret

	case wmAppQuit:
		prompt := wp != 0
		if prompt && !a.confirmQuitIfMutating() {
			return 0
		}
		a.shutdown()
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmClose:
		cfg := a.currentSettings()
		trayReady := a.tray != nil && a.tray.IsAdded()
		if shouldMinimizeOnClose(a.isAdmin, cfg.MinimizeToTray, trayReady) {
			showWindow(hwnd, swHide)
			if a.tray != nil && a.minimizeBalloonShown.CompareAndSwap(false, true) {
				if strings.EqualFold(cfg.Language, "en") {
					a.tray.ShowBalloon("Mole Desktop", "Minimized to System Tray. Double-click the icon to reopen.")
				} else {
					a.tray.ShowBalloon("Mole Desktop", "Đang chạy nền ở System Tray. Nhấp đúp biểu tượng để mở lại.")
				}
			}
			return 0
		}
		if !a.confirmQuitIfMutating() {
			return 0
		}
		a.shutdown()
		if a.origWndProc != 0 {
			return callWindowProc(a.origWndProc, hwnd, msg, wp, lp)
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmQueryEndSession:
		return 1

	case wmEndSession:
		if wp != 0 {
			if active := a.jobMgr.ActiveMutating(); active != nil {
				_ = a.jobMgr.Cancel(active.ID)
			}
			a.shutdown()
			_, _, _ = procPostQuitMessage.Call(0)
		}
		return 0
	}

	if a.origWndProc != 0 {
		return callWindowProc(a.origWndProc, hwnd, msg, wp, lp)
	}
	return 0
}

func (a *desktopShell) confirmQuitIfMutating() bool {
	if a.jobMgr == nil {
		return true
	}
	active := a.jobMgr.ActiveMutating()
	if active == nil {
		return true
	}

	owner := a.hwnd
	if !isWindowVisible(owner) {
		owner = 0
	}

	title := "Mole Desktop — Tác vụ đang chạy / Task Running"
	body := fmt.Sprintf(
		"Tác vụ hệ thống (%s) đang thực thi. Bạn có muốn yêu cầu dừng an toàn sau bước hiện tại và thoát không?\n\nA mutating task (%s) is currently running. Request safe stop after the current step and exit?",
		active.Module,
		active.Module,
	)

	if showMessageBox(owner, title, body, mbYesNo|mbIconWarning|mbDefButton2|mbSetForeground) != idYes {
		return false
	}

	_ = a.jobMgr.Cancel(active.ID)
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.jobMgr.ActiveMutating() == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

func (a *desktopShell) shutdown() {
	a.shutdownOnce.Do(func() {
		if a.hwnd != 0 {
			showWindow(a.hwnd, swHide)
		}
		if a.tray != nil {
			a.tray.Remove()
		}
		if a.schedStop != nil {
			a.schedStop()
		}
		if a.jobMgr != nil {
			a.jobMgr.Shutdown()
		}
		if a.server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = a.server.Shutdown(ctx)
			cancel()
		}
		if a.tracker != nil {
			a.tracker.Wait()
		}
		if a.guard != nil {
			a.guard.Release()
		}
		if a.fallbackIcon != 0 {
			_, _, _ = procDestroyIcon.Call(uintptr(a.fallbackIcon))
			a.fallbackIcon = 0
		}
	})
}

func (a *desktopShell) applyFallbackWindowIcon() {
	if a.hwnd == 0 {
		return
	}
	var hInst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hInst)
	if hInst != 0 {
		r, _, _ := procLoadImageW.Call(uintptr(hInst), uintptr(1), imageIcon, 0, 0, lrDefaultColor|lrShared)
		if r != 0 {
			return
		}
	}
	hIcon, owns := loadAppIcon(a.paths.AppRoot, false)
	if hIcon != 0 {
		if owns {
			a.fallbackIcon = hIcon
		}
		_, _, _ = procSendMessageW.Call(a.hwnd, wmSetIcon, iconBig, uintptr(hIcon))
		_, _, _ = procSendMessageW.Call(a.hwnd, wmSetIcon, iconSmall, uintptr(hIcon))
	}
}

func showMissingWebView2Message() {
	title := "Mole Desktop — Thiếu WebView2 Runtime / Missing WebView2 Runtime"
	msg := "Không tìm thấy Microsoft Edge WebView2 Runtime trên máy tính này.\n" +
		"Vui lòng tải và cài đặt WebView2 Runtime tại:\n" +
		"https://developer.microsoft.com/en-us/microsoft-edge/webview2/\n\n" +
		"Microsoft Edge WebView2 Runtime was not found on this PC.\n" +
		"Please download and install it from:\n" +
		"https://developer.microsoft.com/en-us/microsoft-edge/webview2/"
	showMessageBox(0, title, msg, mbOK|mbIconError|mbSetForeground)
}

func showMessageBox(hwnd uintptr, title, text string, flags uint32) int32 {
	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	textPtr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	ret, _ := windows.MessageBox(windows.HWND(hwnd), textPtr, titlePtr, flags)
	return ret
}

func restoreAndFocusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		showWindow(hwnd, swRestore)
	} else {
		showWindow(hwnd, swShow)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procBringWindowToTop.Call(hwnd)
	_, _, _ = procSetFocus.Call(hwnd)
}

func showWindow(hwnd uintptr, cmd int32) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, uintptr(cmd))
}

func isWindowVisible(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func setWindowLongPtr(hwnd, index, value uintptr) uintptr {
	if runtime.GOARCH == "386" {
		r, _, _ := procSetWindowLongW.Call(hwnd, index, value)
		return r
	}
	r, _, _ := procSetWindowLongPtrW.Call(hwnd, index, value)
	return r
}

func callWindowProc(prev, hwnd, msg, wp, lp uintptr) uintptr {
	r, _, _ := procCallWindowProcW.Call(prev, hwnd, msg, wp, lp)
	return r
}

//go:nosplit
func uintptrToPointer(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

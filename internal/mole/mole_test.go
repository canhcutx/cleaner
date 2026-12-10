package mole

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"mole-desktop/internal/config"
	"mole-desktop/internal/jobs"
	"mole-desktop/internal/security"
)

func TestParseBridgeStreamEventsAndResult(t *testing.T) {
	vnPath := `C:\Users\Nguyễn Văn A\Tài liệu\Dự án\temp.log`
	lines := []string{
		"",
		"\x1b[1;35m➤ User essentials\x1b[0m",
		"  \u25cb User temp files (1.5MB dry)",
		"\uFEFF@@MOLE_EVENT@@" + `{"type":"category_start","message":"Scanning User essentials","timestamp":"2026-12-10T07:00:00Z","data":{"category":"user"}}`,
		"random debug stdout noise without prefix",
		`@@MOLE_EVENT@@{"type":"category_done","message":"User essentials (1.5MB)","data":{"category":"user","items":2}}`,
		`@@MOLE_RESULT@@{"dry_run":true,"cancelled":false,"total_items":2,"total_bytes":1536000,"total_human":"1.5MB","free_space":"120GB","clean_list_file":"C:\\Users\\Nguy\u1ec5n V\u0103n A\\.config\\mole\\clean-list.txt","categories":[{"id":"user","name":"User essentials","status":"dry_run","items":2,"bytes":1536000,"size_human":"1.5MB","paths":[{"description":"User temp files","path":"C:\\Users\\Nguy\u1ec5n V\u0103n A\\T\u00e0i li\u1ec7u\\D\u1ef1 \u00e1n\\temp.log"}]}]}`,
	}

	var events []jobs.Event
	var result CleanResult
	err := parseBridgeLines(lines, func(ev jobs.Event) {
		events = append(events, ev)
	}, &result)
	if err != nil {
		t.Fatalf("parseBridgeLines failed: %v", err)
	}

	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if events[0].Type != "category_start" || events[1].Type != "category_done" {
		t.Fatalf("unexpected event order/types: %+v", events)
	}
	if events[1].Timestamp == "" {
		t.Fatal("expected missing timestamp on second event to be populated")
	}
	if !result.DryRun || result.TotalItems != 2 || len(result.Categories) != 1 {
		t.Fatalf("unexpected CleanResult: %+v", result)
	}
	if len(result.Categories[0].Paths) != 1 || result.Categories[0].Paths[0].Path != vnPath {
		t.Fatalf("Vietnamese path corrupted: got %+v, want %q", result.Categories[0].Paths, vnPath)
	}
}

func TestServiceRefusesExecutionOnIntegrityFailure(t *testing.T) {
	appRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(appRoot, "bin", "analyze.exe"), "fake-analyze")
	mustWriteFile(t, filepath.Join(appRoot, "bin", "status.exe"), "fake-status")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "clean_bridge.ps1"), "# clean")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "uninstall_bridge.ps1"), "# uninstall")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "optimize_bridge.ps1"), "# optimize")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "purge_bridge.ps1"), "# purge")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "installer_bridge.ps1"), "# installer")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "pick_folder.ps1"), "# pick")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bin", "history.ps1"), "# history")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	// Strict Verifier missing hashes for scripts/binaries.
	strictVerifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/lib/core/base.ps1": sha256Hex([]byte("# base")),
		},
	})

	svc := NewService(paths, strictVerifier)
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		t.Fatalf("process %q spawned despite integrity failure (args=%v)", exe, args)
		return nil, nil, -1, errors.New("should not run")
	}

	ctx := context.Background()
	if _, err := svc.Clean(ctx, CleanOptions{DryRun: true}, "", nil); err == nil {
		t.Fatal("Clean succeeded despite missing manifest hash")
	}
	if _, err := svc.History(ctx, 10); err == nil {
		t.Fatal("History succeeded despite missing manifest hash")
	}
	if _, err := svc.AnalyzeOverview(ctx); err == nil {
		t.Fatal("AnalyzeOverview succeeded despite missing manifest hash")
	}
	if _, err := svc.AnalyzePath(ctx, appRoot); err == nil {
		t.Fatal("AnalyzePath succeeded despite missing manifest hash")
	}
	if _, err := svc.AnalyzeRecycle(ctx, []RecycleItem{{Path: `C:\tmp\a.txt`, Size: "1B"}}); err == nil {
		t.Fatal("AnalyzeRecycle succeeded despite missing manifest hash")
	}
	if err := svc.StreamStatus(ctx, "1s", nil); err == nil {
		t.Fatal("StreamStatus succeeded despite missing manifest hash")
	}
	if _, err := svc.StatusSnapshot(ctx); err == nil {
		t.Fatal("StatusSnapshot succeeded despite missing manifest hash")
	}
	if _, err := svc.ListApps(ctx, false); err == nil {
		t.Fatal("ListApps succeeded despite missing manifest hash")
	}
	if _, err := svc.UninstallApps(ctx, []string{"key1"}, "", nil); err == nil {
		t.Fatal("UninstallApps succeeded despite missing manifest hash")
	}
	if _, err := svc.Optimize(ctx, OptimizeOptions{DryRun: true}, "", nil); err == nil {
		t.Fatal("Optimize succeeded despite missing manifest hash")
	}
	if _, err := svc.PurgeScan(ctx); err == nil {
		t.Fatal("PurgeScan succeeded despite missing manifest hash")
	}
	if _, err := svc.PurgeRemove(ctx, []string{`C:\proj\node_modules`}, "", nil); err == nil {
		t.Fatal("PurgeRemove succeeded despite missing manifest hash")
	}
	if _, err := svc.InstallerScan(ctx); err == nil {
		t.Fatal("InstallerScan succeeded despite missing manifest hash")
	}
	if _, err := svc.InstallerRemove(ctx, []string{`C:\Users\A\Downloads\old.msi`}, "", nil); err == nil {
		t.Fatal("InstallerRemove succeeded despite missing manifest hash")
	}
	if _, err := svc.PickFolder(ctx, "Select"); err == nil {
		t.Fatal("PickFolder succeeded despite missing manifest hash")
	}
}

func TestDotSourcedEngineScriptTamperBlocksPowerShellAndHistory(t *testing.T) {
	appRoot := t.TempDir()
	cleanBytes := []byte("# clean bridge\n")
	histBytes := []byte("# history script\n")
	baseBytes := []byte("# base helper\n")

	mustWriteFile(t, filepath.Join(appRoot, "engine", "bridge", "clean_bridge.ps1"), string(cleanBytes))
	mustWriteFile(t, filepath.Join(appRoot, "engine", "bin", "history.ps1"), string(histBytes))
	basePath := filepath.Join(appRoot, "engine", "lib", "core", "base.ps1")
	mustWriteFile(t, basePath, string(baseBytes))

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex(cleanBytes),
			"engine/bin/history.ps1":         sha256Hex(histBytes),
			"engine/lib/core/base.ps1":       sha256Hex(baseBytes),
		},
	})

	svc := NewService(paths, verifier)
	runnerCalls := 0
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		runnerCalls++
		if strings.Contains(strings.Join(args, " "), "clean_bridge.ps1") {
			onLine(`@@MOLE_RESULT@@{"dry_run":true,"cancelled":false,"total_items":0,"total_bytes":0,"total_human":"0B","free_space":"100GB","categories":[]}`)
			return nil, nil, 0, nil
		}
		return []byte(`{"limit":10,"sessions":[],"operations":[]}`), nil, 0, nil
	}

	ctx := context.Background()
	if _, err := svc.Clean(ctx, CleanOptions{DryRun: true}, "", nil); err != nil {
		t.Fatalf("Clean failed with valid engine files: %v", err)
	}
	if _, err := svc.History(ctx, 10); err != nil {
		t.Fatalf("History failed with valid engine files: %v", err)
	}
	if runnerCalls != 2 {
		t.Fatalf("runnerCalls = %d, want 2 before tampering", runnerCalls)
	}

	// Flip 1 byte in dot-sourced engine/lib/core/base.ps1 while leaving entry scripts intact.
	tampered := append([]byte(nil), baseBytes...)
	tampered[0] ^= 0x01
	if err := os.WriteFile(basePath, tampered, 0o600); err != nil {
		t.Fatalf("tamper base.ps1: %v", err)
	}

	runnerCalls = 0
	if _, err := svc.Clean(ctx, CleanOptions{DryRun: true}, "", nil); err == nil {
		t.Fatal("expected Clean to fail when dot-sourced engine/lib/core/base.ps1 is tampered")
	}
	if _, err := svc.History(ctx, 10); err == nil {
		t.Fatal("expected History to fail when dot-sourced engine/lib/core/base.ps1 is tampered")
	}
	if runnerCalls != 0 {
		t.Fatalf("PowerShell runner spawned %d times despite tampered dot-sourced script", runnerCalls)
	}

	// Removing dot-sourced base.ps1 must also block execution before spawning PowerShell.
	if err := os.Remove(basePath); err != nil {
		t.Fatalf("remove base.ps1: %v", err)
	}
	if _, err := svc.Clean(ctx, CleanOptions{DryRun: true}, "", nil); err == nil {
		t.Fatal("expected Clean to fail when dot-sourced engine/lib/core/base.ps1 is missing")
	}
	if _, err := svc.History(ctx, 10); err == nil {
		t.Fatal("expected History to fail when dot-sourced engine/lib/core/base.ps1 is missing")
	}
	if runnerCalls != 0 {
		t.Fatalf("PowerShell runner spawned %d times despite missing dot-sourced script", runnerCalls)
	}
}

func TestAnalyzeReportMarksWhitelistedEntries(t *testing.T) {
	appRoot := t.TempDir()
	analyzePath := filepath.Join(appRoot, "bin", "analyze.exe")
	analyzeBytes := []byte("stub-analyze")
	mustWriteFile(t, analyzePath, string(analyzeBytes))

	paths := config.ResolvePaths(appRoot)
	paths.WhitelistTxt = filepath.Join(appRoot, "config", "whitelist.txt")
	vnProtected := `C:\Users\Nguyễn Văn A\Tài liệu\Mật`
	if err := config.WriteWhitelist(paths.WhitelistTxt, []string{
		vnProtected,
		`D:\Cache\*`,
	}); err != nil {
		t.Fatalf("WriteWhitelist failed: %v", err)
	}

	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"bin/analyze.exe": sha256Hex(analyzeBytes),
		},
	})

	svc := NewService(paths, verifier)
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		if !useJobObject {
			t.Fatal("expected analyze scan to use Win32 Job Object containment")
		}
		payload := map[string]any{
			"scan_status": "complete",
			"path":        `C:\Users\Nguyễn Văn A\Tài liệu`,
			"overview":    false,
			"total_size":  1000,
			"entries": []map[string]any{
				{"scan_status": "complete", "name": "Mật", "path": vnProtected, "size": 500, "is_dir": true},
				{"scan_status": "complete", "name": "Cần giữ", "path": `C:\Users\Nguyễn Văn A\Tài liệu`, "size": 700, "is_dir": true},
				{"scan_status": "complete", "name": "Bình thường", "path": `C:\Users\Nguyễn Văn A\Tài liệu\Khác`, "size": 300, "is_dir": true},
				{"scan_status": "complete", "name": "tmp.bin", "path": `D:\Cache\sub\tmp.bin`, "size": 100, "is_dir": false},
			},
			"large_files": []map[string]any{
				{"name": "secret.zip", "path": vnProtected + `\secret.zip`, "size": 400},
				{"name": "movie.mkv", "path": `D:\Videos\movie.mkv`, "size": 900},
			},
		}
		raw, _ := json.Marshal(payload)
		return raw, nil, 0, nil
	}

	report, err := svc.AnalyzePath(context.Background(), `C:\Users\Nguyễn Văn A\Tài liệu`)
	if err != nil {
		t.Fatalf("AnalyzePath failed: %v", err)
	}
	if len(report.Entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(report.Entries))
	}
	if !report.Entries[0].Whitelisted || report.Entries[0].WhitelistReason == "" {
		t.Fatalf("expected exact Vietnamese entry to be whitelisted, got %+v", report.Entries[0])
	}
	if !report.Entries[1].Whitelisted || !strings.Contains(report.Entries[1].WhitelistReason, "contains") {
		t.Fatalf("expected parent of whitelisted Vietnamese child to be marked whitelisted, got %+v", report.Entries[1])
	}
	if report.Entries[2].Whitelisted {
		t.Fatalf("expected sibling entry not to be whitelisted, got %+v", report.Entries[2])
	}
	if !report.Entries[3].Whitelisted {
		t.Fatalf("expected wildcard match D:\\Cache\\sub\\tmp.bin to be whitelisted, got %+v", report.Entries[3])
	}
	if len(report.LargeFiles) != 2 {
		t.Fatalf("got %d large files, want 2", len(report.LargeFiles))
	}
	if !report.LargeFiles[0].Whitelisted || report.LargeFiles[1].Whitelisted {
		t.Fatalf("unexpected large file whitelist annotation: %+v", report.LargeFiles)
	}
}

func TestCleanCooperativeCancelAndArgs(t *testing.T) {
	appRoot := t.TempDir()
	bridgePath := filepath.Join(appRoot, "engine", "bridge", "clean_bridge.ps1")
	mustWriteFile(t, bridgePath, "# clean")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex([]byte("# clean")),
		},
	})

	svc := NewService(paths, verifier)
	var capturedUseJob bool
	var capturedArgs []string
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		capturedUseJob = useJobObject
		capturedArgs = append([]string(nil), args...)
		onLine(`@@MOLE_EVENT@@{"type":"category_done","message":"User essentials (10KB)","data":{"category":"user"}}`)
		onLine(`@@MOLE_RESULT@@{"dry_run":false,"cancelled":true,"total_items":1,"total_bytes":10240,"total_human":"10KB","free_space":"90GB","categories":[{"id":"user","name":"User essentials","status":"completed","items":1,"bytes":10240,"size_human":"10KB"},{"id":"browsers","name":"Browser caches","status":"cancelled_remaining","items":0,"bytes":0,"size_human":"0B"}]}`)
		return nil, nil, 0, nil
	}

	var seenEvents []jobs.Event
	res, err := svc.Clean(context.Background(), CleanOptions{
		DryRun:     false,
		GameMedia:  true,
		GpuShaders: false,
		System:     false,
	}, `C:\temp\cancel.flag`, func(ev jobs.Event) {
		seenEvents = append(seenEvents, ev)
	})

	if !errors.Is(err, jobs.ErrCooperativeCancel) {
		t.Fatalf("expected ErrCooperativeCancel, got %v", err)
	}
	if capturedUseJob {
		t.Fatal("mutating Clean must not use Win32 Job Object hard kill")
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "user,browsers,apps_cache,dev,apps,game_media") {
		t.Fatalf("unexpected -Categories args: %v", capturedArgs)
	}
	if !strings.Contains(joined, "-CancelFile") {
		t.Fatalf("expected -CancelFile in args: %v", capturedArgs)
	}
	if res.TotalItems != 1 || len(seenEvents) != 1 || !res.Cancelled {
		t.Fatalf("unexpected clean result/events: res=%+v events=%+v", res, seenEvents)
	}
}

func TestPickFolderAndHistoryAdapters(t *testing.T) {
	appRoot := t.TempDir()
	pickPath := filepath.Join(appRoot, "engine", "bridge", "pick_folder.ps1")
	histPath := filepath.Join(appRoot, "engine", "bin", "history.ps1")
	mustWriteFile(t, pickPath, "# pick")
	mustWriteFile(t, histPath, "# history")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bridge/pick_folder.ps1": sha256Hex([]byte("# pick")),
			"engine/bin/history.ps1":        sha256Hex([]byte("# history")),
		},
	})

	svc := NewService(paths, verifier)
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "pick_folder.ps1") {
			if !strings.Contains(joined, "-STA") {
				t.Fatalf("pick_folder.ps1 must run with -STA, got %v", args)
			}
			line := `@@MOLE_RESULT@@{"path":"C:\\Users\\Nguy\u1ec5n V\u0103n A\\D\u1ef1 \u00e1n","cancelled":false}`
			onLine(line)
			return []byte(line + "\n"), nil, 0, nil
		}
		if strings.Contains(joined, "history.ps1") {
			t.Fatalf("History must pass script path via env, not in -Command args: %v", args)
		}
		if strings.Contains(strings.Join(env, "\n"), "MOLE_HISTORY_SCRIPT=") {
			return []byte(`{"limit":20,"sessions":[],"operations":[]}`), nil, 0, nil
		}
		return nil, nil, 1, errors.New("unexpected command")
	}

	picked, err := svc.PickFolder(context.Background(), "Chọn thư mục")
	if err != nil {
		t.Fatalf("PickFolder failed: %v", err)
	}
	if picked != `C:\Users\Nguyễn Văn A\Dự án` {
		t.Fatalf("got picked=%q, want Vietnamese path", picked)
	}

	rawHist, err := svc.History(context.Background(), 0)
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if !json.Valid(rawHist) {
		t.Fatalf("History returned invalid JSON: %s", string(rawHist))
	}
	if _, err := svc.History(context.Background(), -5); err == nil {
		t.Fatal("expected History to reject negative limit")
	}
}

func TestUninstallPurgeInstallerOptimizeAndStatusAdapters(t *testing.T) {
	appRoot := t.TempDir()
	files := map[string]string{
		"bin/status.exe":                     "stub-status",
		"bin/analyze.exe":                    "stub-analyze",
		"engine/bridge/uninstall_bridge.ps1": "# uninstall",
		"engine/bridge/optimize_bridge.ps1":  "# optimize",
		"engine/bridge/purge_bridge.ps1":     "# purge",
		"engine/bridge/installer_bridge.ps1": "# installer",
		"engine/lib/core/base.ps1":           "# base",
	}
	manifestFiles := make(map[string]string, len(files))
	for rel, body := range files {
		mustWriteFile(t, filepath.Join(appRoot, filepath.FromSlash(rel)), body)
		manifestFiles[rel] = sha256Hex([]byte(body))
	}

	paths := config.ResolvePaths(appRoot)
	paths.WhitelistTxt = filepath.Join(appRoot, "config", "whitelist.txt")
	verifier := security.NewVerifier(appRoot, security.Manifest{Files: manifestFiles})
	svc := NewService(paths, verifier)

	var seenTempPaths []string
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		if strings.HasSuffix(exe, "status.exe") {
			if args[0] == "--json" {
				return []byte(`{"cpu":{"usage":12.5}}`), nil, 0, nil
			}
			onLine("")
			onLine("not-json-noise")
			onLine(`{"cpu":{"usage":15.0}}`)
			return nil, nil, 0, nil
		}
		if strings.HasSuffix(exe, "analyze.exe") {
			if args[0] == "--recycle-json" {
				if !strings.Contains(strings.Join(env, "\n"), "MOLE_WHITELIST_PATH=") {
					t.Fatalf("expected MOLE_WHITELIST_PATH in env, got %v", env)
				}
				return []byte(`{"results":[{"path":"C:\\tmp\\old.log","status":"recycled"}]}`), nil, 0, nil
			}
			return []byte(`{"scan_status":"complete","path":"","overview":true,"entries":[],"total_size":0}`), nil, 0, nil
		}

		joined := strings.Join(args, " ")
		for i, a := range args {
			if (a == "-KeysFile" || a == "-PathsFile") && i+1 < len(args) {
				raw, err := os.ReadFile(args[i+1])
				if err != nil {
					t.Fatalf("expected temp file %s to exist during bridge run: %v", args[i+1], err)
				}
				if !json.Valid(raw) {
					t.Fatalf("invalid JSON in temp file %s: %s", args[i+1], string(raw))
				}
				seenTempPaths = append(seenTempPaths, args[i+1])
			}
		}

		switch {
		case strings.Contains(joined, "uninstall_bridge.ps1") && strings.Contains(joined, "-Action list"):
			line := `@@MOLE_RESULT@@{"apps":[{"key":"registry:HKCU\\Foo","id":"registry:HKCU\\Foo","name":"Ứng dụng Việt","source":"Registry","size":"12.0MB","size_bytes":12582912,"uninstall_method":"unins000.exe"}],"count":1}`
			onLine(line)
		case strings.Contains(joined, "uninstall_bridge.ps1") && strings.Contains(joined, "-Action uninstall"):
			if useJobObject {
				t.Fatal("UninstallApps must not use Win32 Job Object")
			}
			line := `@@MOLE_RESULT@@{"cancelled":false,"success_count":0,"partial_count":1,"remaining_count":0,"fail_count":0,"apps":[{"key":"registry:HKCU\\Foo","name":"Ứng dụng Việt","status":"partial_leftover","app_uninstalled":true,"leftover_path":"C:\\Program Files\\Foo","leftover_status":"admin_required","leftover_admin_required":true,"detail":"Requires Administrator"}]}`
			onLine(line)
		case strings.Contains(joined, "optimize_bridge.ps1"):
			if strings.Contains(joined, "sfc") || strings.Contains(joined, "dism") {
				t.Fatalf("default Optimize tasks must exclude both sfc and dism, got %v", args)
			}
			line := `@@MOLE_RESULT@@{"dry_run":true,"cancelled":false,"optimizations_applied":3,"issues_found":0,"issues_fixed":0,"health":{"memory_total_gb":16,"memory_used_gb":8,"memory_used_percent":50,"disk_total_gb":500,"disk_used_gb":200,"disk_used_percent":40,"uptime_days":1.2,"cpu_name":"Test CPU","cpu_cores":8},"startup_programs":[{"name":"OneDrive","command":"onedrive.exe","location":"HKCU","enabled":true}],"tasks":[{"id":"health","status":"completed"}]}`
			onLine(line)
		case strings.Contains(joined, "purge_bridge.ps1") && strings.Contains(joined, "-Action scan"):
			line := `@@MOLE_RESULT@@{"cancelled":false,"search_paths":["C:\\Projects"],"held_count":0,"total_size_bytes":4096,"total_size_human":"4.0KB","projects":[{"path":"C:\\Projects\\App","name":"App","display_path":"C:\\Projects\\App","marker":"package.json","total_size_bytes":4096,"total_size_human":"4.0KB","artifacts":[{"path":"C:\\Projects\\App\\node_modules","project":"C:\\Projects\\App","project_path":"C:\\Projects\\App","name":"node_modules","type":"Directory","language":"JavaScript/Node.js","size_bytes":4096,"size_human":"4.0KB","age_days":10,"held_by":""}]}],"artifacts":[{"path":"C:\\Projects\\App\\node_modules","project":"C:\\Projects\\App","project_path":"C:\\Projects\\App","name":"node_modules","type":"Directory","language":"JavaScript/Node.js","size_bytes":4096,"size_human":"4.0KB","age_days":10,"held_by":""}]}`
			onLine(line)
		case strings.Contains(joined, "purge_bridge.ps1") && strings.Contains(joined, "-Action remove"):
			line := `@@MOLE_RESULT@@{"cancelled":true,"removed_count":0,"held_count":0,"failed_count":0,"bytes_freed":0,"total_human":"0B","results":[{"path":"C:\\Projects\\App\\node_modules","status":"cancelled_remaining","bytes":0}]}`
			onLine(line)
		case strings.Contains(joined, "installer_bridge.ps1") && strings.Contains(joined, "-Action scan"):
			line := `@@MOLE_RESULT@@{"downloads_dir":"C:\\Users\\Test\\Downloads","held_count":0,"count":1,"total_bytes":2048,"total_human":"2.0KB","items":[{"path":"C:\\Users\\Test\\Downloads\\setup.msi","name":"setup.msi","size_bytes":2048,"size_human":"2.0KB","age_days":30}]}`
			onLine(line)
		case strings.Contains(joined, "installer_bridge.ps1") && strings.Contains(joined, "-Action remove"):
			line := `@@MOLE_RESULT@@{"cancelled":false,"recycled_count":1,"bytes_recycled":2048,"total_human":"2.0KB","held_count":0,"kept_count":0,"results":[{"path":"C:\\Users\\Test\\Downloads\\setup.msi","name":"setup.msi","status":"recycled","bytes":2048}]}`
			onLine(line)
		}
		return nil, nil, 0, nil
	}

	ctx := context.Background()

	snap, err := svc.StatusSnapshot(ctx)
	if err != nil || !json.Valid(snap) {
		t.Fatalf("StatusSnapshot failed: %v (%s)", err, string(snap))
	}

	var streamed []json.RawMessage
	if err := svc.StreamStatus(ctx, "", func(raw json.RawMessage) {
		streamed = append(streamed, raw)
	}); err != nil || len(streamed) != 1 {
		t.Fatalf("StreamStatus unexpected: err=%v count=%d", err, len(streamed))
	}

	overview, err := svc.AnalyzeOverview(ctx)
	if err != nil || !overview.Overview {
		t.Fatalf("AnalyzeOverview failed: %+v err=%v", overview, err)
	}

	recycled, err := svc.AnalyzeRecycle(ctx, []RecycleItem{{Path: `C:\tmp\old.log`, Size: "1KB"}})
	if err != nil || len(recycled) != 1 || recycled[0].Status != "recycled" {
		t.Fatalf("AnalyzeRecycle failed: %+v err=%v", recycled, err)
	}

	apps, err := svc.ListApps(ctx, true)
	if err != nil || len(apps) != 1 || apps[0].Name != "Ứng dụng Việt" {
		t.Fatalf("ListApps failed: %+v err=%v", apps, err)
	}

	uRes, err := svc.UninstallApps(ctx, []string{"registry:HKCU\\Foo"}, "", nil)
	if err != nil || uRes.PartialCount != 1 || !uRes.Apps[0].LeftoverAdminRequired {
		t.Fatalf("UninstallApps failed: %+v err=%v", uRes, err)
	}

	optRes, err := svc.Optimize(ctx, OptimizeOptions{DryRun: true}, "", nil)
	if err != nil || optRes.Health == nil || len(optRes.StartupPrograms) != 1 {
		t.Fatalf("Optimize failed: %+v err=%v", optRes, err)
	}

	pScan, err := svc.PurgeScan(ctx)
	if err != nil || len(pScan.Projects) != 1 || len(pScan.Artifacts) != 1 {
		t.Fatalf("PurgeScan failed: %+v err=%v", pScan, err)
	}

	pRem, err := svc.PurgeRemove(ctx, []string{`C:\Projects\App\node_modules`}, `C:\tmp\c.flag`, nil)
	if !errors.Is(err, jobs.ErrCooperativeCancel) || !pRem.Cancelled {
		t.Fatalf("PurgeRemove expected ErrCooperativeCancel, got res=%+v err=%v", pRem, err)
	}

	iScan, err := svc.InstallerScan(ctx)
	if err != nil || iScan.Count != 1 {
		t.Fatalf("InstallerScan failed: %+v err=%v", iScan, err)
	}

	iRem, err := svc.InstallerRemove(ctx, []string{`C:\Users\Test\Downloads\setup.msi`}, "", nil)
	if err != nil || iRem.RecycledCount != 1 {
		t.Fatalf("InstallerRemove failed: %+v err=%v", iRem, err)
	}

	for _, tmp := range seenTempPaths {
		if _, statErr := os.Stat(tmp); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected temp JSON file %s to be cleaned up, stat err=%v", tmp, statErr)
		}
	}

	var revealed string
	svc.startExplorer = func(p string) error {
		revealed = p
		return nil
	}
	targetFile := filepath.Join(appRoot, "bin", "status.exe")
	if err := svc.RevealInExplorer(targetFile); err != nil {
		t.Fatalf("RevealInExplorer failed: %v", err)
	}
	if revealed != targetFile {
		t.Fatalf("RevealInExplorer called with %q, want %q", revealed, targetFile)
	}
	if err := svc.RevealInExplorer(filepath.Join(appRoot, "missing.txt")); err == nil {
		t.Fatal("expected RevealInExplorer on missing path to fail")
	}
}

func TestParseBridgeStreamMissingResultAndMalformedEvent(t *testing.T) {
	if err := parseBridgeLines([]string{`@@MOLE_EVENT@@{"type":"ok"}`}, nil, &CleanResult{}); err == nil {
		t.Fatal("expected error when @@MOLE_RESULT@@ is missing")
	}

	var events []jobs.Event
	var res struct {
		OK bool `json:"ok"`
	}
	err := parseBridgeLines([]string{
		`@@MOLE_EVENT@@{bad-json`,
		`@@MOLE_EVENT@@{"message":"still works","step":1}`,
		`@@MOLE_RESULT@@{"ok":true}`,
	}, func(ev jobs.Event) {
		events = append(events, ev)
	}, &res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.OK || len(events) != 1 || events[0].Type != "progress" {
		t.Fatalf("unexpected parse result: res=%+v events=%+v", res, events)
	}
}

func TestHistoryPassesPathWithSpacesAndMetacharactersViaEnv(t *testing.T) {
	baseRoot := t.TempDir()
	appRoot := filepath.Join(baseRoot, "My Mole & App; $(calc)")
	histPath := filepath.Join(appRoot, "engine", "bin", "history.ps1")
	mustWriteFile(t, histPath, "# history")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bin/history.ps1": sha256Hex([]byte("# history")),
		},
	})

	svc := NewService(paths, verifier)
	var gotArgs []string
	var gotEnv []string
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		gotArgs = append([]string(nil), args...)
		gotEnv = append([]string(nil), env...)
		return []byte(`{"limit":15,"sessions":[],"operations":[]}`), nil, 0, nil
	}

	raw, err := svc.History(context.Background(), 15)
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("invalid JSON: %s", string(raw))
	}

	wantScriptEnv := "MOLE_HISTORY_SCRIPT=" + histPath
	wantLimitEnv := "MOLE_HISTORY_LIMIT=15"
	envJoined := strings.Join(gotEnv, "\n")
	if !strings.Contains(envJoined, wantScriptEnv) {
		t.Fatalf("expected %q in env, got %v", wantScriptEnv, gotEnv)
	}
	if !strings.Contains(envJoined, wantLimitEnv) {
		t.Fatalf("expected %q in env, got %v", wantLimitEnv, gotEnv)
	}
	if len(gotArgs) != 6 || gotArgs[4] != "-Command" {
		t.Fatalf("expected constant 6-arg -Command invocation without trailing path/limit args, got %v", gotArgs)
	}
	if strings.Contains(gotArgs[5], histPath) || strings.Contains(gotArgs[5], "My Mole") {
		t.Fatalf("script path must not be interpolated into -Command block: %q", gotArgs[5])
	}
}

func TestOptimizeDefaultTasksExcludeSfcAndDismAndAllowExplicitDism(t *testing.T) {
	appRoot := t.TempDir()
	bridgePath := filepath.Join(appRoot, "engine", "bridge", "optimize_bridge.ps1")
	mustWriteFile(t, bridgePath, "# optimize")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bridge/optimize_bridge.ps1": sha256Hex([]byte("# optimize")),
		},
	})
	svc := NewService(paths, verifier)

	var seenTasks []string
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		for i, a := range args {
			if a == "-Tasks" && i+1 < len(args) {
				seenTasks = append(seenTasks, args[i+1])
			}
		}
		onLine(`@@MOLE_RESULT@@{"dry_run":true,"cancelled":false,"optimizations_applied":0,"issues_found":0,"issues_fixed":0,"tasks":[]}`)
		return nil, nil, 0, nil
	}

	if _, err := svc.Optimize(context.Background(), OptimizeOptions{DryRun: true}, "", nil); err != nil {
		t.Fatalf("default Optimize failed: %v", err)
	}
	if _, err := svc.Optimize(context.Background(), OptimizeOptions{Tasks: []string{"health", "dism"}, DryRun: true}, "", nil); err != nil {
		t.Fatalf("explicit dism Optimize failed: %v", err)
	}

	if len(seenTasks) != 2 {
		t.Fatalf("expected 2 calls, got %v", seenTasks)
	}
	defaultCSV := "," + seenTasks[0] + ","
	if strings.Contains(defaultCSV, ",sfc,") || strings.Contains(defaultCSV, ",dism,") {
		t.Fatalf("default tasks must exclude both sfc and dism, got %q", seenTasks[0])
	}
	if seenTasks[0] != "health,disk_health,disk_optimize,dns,network,startup,windows_update" {
		t.Fatalf("unexpected default task list: %q", seenTasks[0])
	}
	if seenTasks[1] != "health,dism" {
		t.Fatalf("expected explicit dism task list, got %q", seenTasks[1])
	}
}

func TestHistoryRealPowerShellWithSpacesAndMetacharacters(t *testing.T) {
	baseRoot := t.TempDir()
	appRoot := filepath.Join(baseRoot, "My Mole & App; $(calc)")
	histPath := filepath.Join(appRoot, "engine", "bin", "history.ps1")
	histScript := `param([switch]$Json, [int]$Limit = 20)
$vn = 'C:\Users\Nguy' + [char]0x1EC5 + 'n V' + [char]0x0103 + 'n A\T' + [char]0x00E0 + 'i li' + [char]0x1EC7 + 'u'
[pscustomobject]@{ limit = $Limit; logs = @{ operations = $vn }; sessions = @(); operations = @() } | ConvertTo-Json -Compress
`
	mustWriteFile(t, histPath, histScript)
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bin/history.ps1": sha256Hex([]byte(histScript)),
		},
	})

	svc := NewService(paths, verifier)
	raw, err := svc.History(context.Background(), 15)
	if err != nil {
		t.Fatalf("real PowerShell History failed on path with spaces/metacharacters: %v", err)
	}

	var decoded struct {
		Limit int `json:"limit"`
		Logs  struct {
			Operations string `json:"operations"`
		} `json:"logs"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode History JSON failed: %v (%s)", err, string(raw))
	}
	if decoded.Limit != 15 {
		t.Fatalf("got limit=%d, want 15", decoded.Limit)
	}
	wantVN := `C:\Users\Nguyễn Văn A\Tài liệu`
	if decoded.Logs.Operations != wantVN {
		t.Fatalf("Vietnamese path mangled: got %q, want %q", decoded.Logs.Operations, wantVN)
	}
}

func TestUninstallAppsDryRunOption(t *testing.T) {
	appRoot := t.TempDir()
	bridgePath := filepath.Join(appRoot, "engine", "bridge", "uninstall_bridge.ps1")
	mustWriteFile(t, bridgePath, "# uninstall")
	mustWriteFile(t, filepath.Join(appRoot, "engine", "lib", "core", "base.ps1"), "# base")

	paths := config.ResolvePaths(appRoot)
	verifier := security.NewVerifier(appRoot, security.Manifest{
		Files: map[string]string{
			"engine/bridge/uninstall_bridge.ps1": sha256Hex([]byte("# uninstall")),
		},
	})
	svc := NewService(paths, verifier)

	var gotArgs []string
	var gotUseJobObject bool
	svc.runner = func(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) ([]byte, []byte, int, error) {
		gotUseJobObject = useJobObject
		gotArgs = append([]string(nil), args...)
		onLine(`@@MOLE_RESULT@@{"cancelled":false,"success_count":0,"partial_count":0,"remaining_count":0,"fail_count":0,"apps":[{"key":"registry:HKCU\\Foo","name":"Foo","status":"dry_run","app_uninstalled":false,"detail":"MSI silent"}]}`)
		return nil, nil, 0, nil
	}

	res, err := svc.UninstallAppsWithOptions(context.Background(), UninstallOptions{
		Keys:   []string{`registry:HKCU\Foo`},
		DryRun: true,
	}, "", nil)
	if err != nil {
		t.Fatalf("UninstallAppsWithOptions dry-run failed: %v", err)
	}
	if !gotUseJobObject {
		t.Fatal("expected dry-run uninstall to enable Win32 Job Object containment")
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "-DryRun") {
		t.Fatalf("expected -DryRun flag in args, got %v", gotArgs)
	}
	if len(res.Apps) != 1 || res.Apps[0].Status != "dry_run" {
		t.Fatalf("unexpected dry-run uninstall result: %+v", res)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestBuildExplorerCmdLine(t *testing.T) {
	cases := []struct {
		name        string
		explorerExe string
		absPath     string
		wantCmdLine string
		wantArg0    string
		wantArg1    string
	}{
		{
			name:        "path with spaces",
			explorerExe: `C:\Windows\explorer.exe`,
			absPath:     `C:\Program Files\Mole App\readme.txt`,
			wantCmdLine: `C:\Windows\explorer.exe /select,"C:\Program Files\Mole App\readme.txt"`,
			wantArg0:    `C:\Windows\explorer.exe`,
			wantArg1:    `/select,C:\Program Files\Mole App\readme.txt`,
		},
		{
			name:        "Vietnamese Unicode path with spaces",
			explorerExe: `C:\Windows\explorer.exe`,
			absPath:     `C:\Users\Nguyễn Văn A\Tài liệu\hợp đồng.pdf`,
			wantCmdLine: `C:\Windows\explorer.exe /select,"C:\Users\Nguyễn Văn A\Tài liệu\hợp đồng.pdf"`,
			wantArg0:    `C:\Windows\explorer.exe`,
			wantArg1:    `/select,C:\Users\Nguyễn Văn A\Tài liệu\hợp đồng.pdf`,
		},
		{
			name:        "drive root does not use /select,",
			explorerExe: `C:\Windows\explorer.exe`,
			absPath:     `D:\`,
			wantCmdLine: `C:\Windows\explorer.exe D:\`,
			wantArg0:    `C:\Windows\explorer.exe`,
			wantArg1:    `D:\`,
		},
		{
			name:        "explorerExe with spaces is quoted",
			explorerExe: `C:\Custom Dir\explorer.exe`,
			absPath:     `D:\Dự án\app.log`,
			wantCmdLine: `"C:\Custom Dir\explorer.exe" /select,"D:\Dự án\app.log"`,
			wantArg0:    `C:\Custom Dir\explorer.exe`,
			wantArg1:    `/select,D:\Dự án\app.log`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildExplorerCmdLine(tc.explorerExe, tc.absPath)
			if got != tc.wantCmdLine {
				t.Fatalf("buildExplorerCmdLine(%q, %q) = %q, want %q", tc.explorerExe, tc.absPath, got, tc.wantCmdLine)
			}

			cmdPtr, err := windows.UTF16PtrFromString(got)
			if err != nil {
				t.Fatalf("UTF16PtrFromString: %v", err)
			}
			var argc int32
			argv, err := windows.CommandLineToArgv(cmdPtr, &argc)
			if err != nil {
				t.Fatalf("CommandLineToArgv(%q): %v", got, err)
			}
			defer windows.LocalFree(windows.Handle(unsafe.Pointer(argv)))
			if argc != 2 {
				t.Fatalf("argc = %d, want 2 for %q", argc, got)
			}
			arg0 := windows.UTF16ToString(argv[0][:])
			arg1 := windows.UTF16ToString(argv[1][:])
			if arg0 != tc.wantArg0 || arg1 != tc.wantArg1 {
				t.Fatalf("parsed args = (%q, %q), want (%q, %q)", arg0, arg1, tc.wantArg0, tc.wantArg1)
			}
		})
	}
}

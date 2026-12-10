# Mole Desktop for Windows — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a complete, secure, bilingual (VN/EN) Windows desktop application on top of `tw93/mole` (`windows` branch) with all 7 Mole modules, History, Whitelist, System Tray, safe Scheduled Auto-Clean, GitHub Releases Auto-Update (SHA-256 verified), Privacy-First Telemetry, `garble` obfuscation, SHA-256 engine integrity verification, Inno Setup installer, and Portable ZIP output.

**Architecture:** A pure-Go (`CGO_ENABLED=0`) Windows desktop executable (`MoleDesktop.exe`) hosts a Microsoft Edge WebView2 window (`jchv/go-webview2`) backed by an authenticated local HTTP/SSE API (`127.0.0.1:0`, embedded vanilla HTML/CSS/ES-module SPA). It executes the compiled upstream Go tools (`bin/analyze.exe` with `--recycle-json`, `bin/status.exe`) and vendored upstream PowerShell 5.1 modules (`engine/bin/`, `engine/lib/`) through thin JSON bridge scripts (`engine/bridge/`), gated by an embedded SHA-256 integrity manifest and managed via Win32 Job Objects + cooperative cancellation.

**Tech Stack:** Go 1.24+ (`CGO_ENABLED=0`), `jchv/go-webview2`, `mvdan.cc/garble`, Windows PowerShell 5.1, Win32 APIs (`golang.org/x/sys/windows`), Vanilla HTML/CSS/ES Modules (`go:embed`), Inno Setup 6.

**Spec:** [mole-desktop-design.md](file:///C:/Users/Admin/.gemini/antigravity/brain/f33d4111-62ff-4bb3-a4f5-207422133411/mole-desktop-design.md) (mirrored into `docs/superpowers/specs/2026-12-10-mole-desktop-design.md` in Task 1)

## Global Constraints

- Target OS: Windows 10/11 x64 with built-in PowerShell 5.1 and Edge WebView2 Runtime (split-token local Administrator model; no separate-account UAC profile switching).
- Pure Go build (`CGO_ENABLED=0`, zero `gcc`/`cl`, zero Node.js/npm build step); release binaries obfuscated with `garble -literals -tiny`.
- License: GPL-3.0 (`LICENSE` retained from `tw93/mole` with upstream attribution).
- Shared Mole CLI config paths: `%USERPROFILE%\.config\mole\whitelist.txt` (UTF-8 with BOM + trailing newline), `purge_paths.txt`, `operations.log`, `clean-list.txt`; desktop-specific `%USERPROFILE%\.config\mole\desktop.json` and `telemetry.jsonl`.
- Zero embedded secrets or GitHub tokens anywhere in the codebase or binary.
- All child processes run hidden (`CREATE_NO_WINDOW = 0x08000000`) via `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass` with UTF-8 encoding.
- Safety invariants: preview-before-delete on manual operations; checkboxes unselected by default in `Purge`, `Installer`, `Analyze`; `SFC`/`DISM` unchecked by default in `Optimize`; elevated Admin instances exit completely on close (never stay in System Tray); outbound Telemetry webhook defaults to OFF (`webhook_enabled: false`) even when URL is pre-filled.

## Review Focus

1. **Vietnamese/Unicode paths & app names** (e.g., `C:\Users\Nguyễn Văn A\Tài liệu\Dự án`) flowing across `whitelist.txt` (UTF-8 BOM), PowerShell 5.1 bridges, and `analyze.exe --json` must round-trip without mojibake → pinned in **Task 1** (`TestWhitelistRoundTripUnicodeBOM`) and **Task 5** (bridge smoke test).
2. **Deleting a parent folder containing a whitelisted child in `Analyze`** (e.g., `D:\Work\Secret` is whitelisted and user tries to recycle `D:\Work`) must be rejected → pinned in **Task 2** (`TestWhitelistBlocksParentOfProtectedChild`) and **Task 3** (`TestRecycleJSONRejectsWhitelistedAncestor`).
3. **GitHub Releases `302` redirect to an unapproved host or corrupted installer SHA-256** during Auto-Update must abort cleanly and delete any downloaded file → pinned in **Task 6** (`TestUpdaterRejectsUntrustedRedirectHost`, `TestUpdaterDeletesFileOnChecksumMismatch`).
4. **A 1-byte tampered PowerShell script or binary in `engine/` or `bin/`** must fail SHA-256 verification before any child process spawns → pinned in **Task 2** (`TestVerifierRejectsTamperedFile`).
5. **Tab switching / window close during an active mutating job** must preserve preview/job state across tab switches and cooperatively cancel between steps without hard-killing an active child (`msiexec`/`sfc`/`dism`) → pinned in **Task 4** (`TestJobManagerCooperativeCancelAndMutatingLock`).

---

## File Structure Map

```text
C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\
├── LICENSE, README.md, build-config.json, go.mod, go.sum
├── docs/superpowers/specs/2026-12-10-mole-desktop-design.md
├── docs/superpowers/plans/2026-12-10-mole-desktop.md
├── cmd/mole-desktop/
│   ├── main.go, tray_windows.go, single_instance_windows.go, elevate_windows.go
├── internal/
│   ├── config/     (paths.go, settings.go, whitelist_io.go, buildinfo.go, *_test.go)
│   ├── security/   (manifest.go, manifest_dev.go, manifest_release.go, manifest.json, whitelist.go, *_test.go)
│   ├── jobs/       (jobobject_windows.go, manager.go, runner.go, *_test.go)
│   ├── mole/       (status.go, analyze.go, clean.go, uninstall.go, optimize.go, purge.go, installer.go, history.go, fs_actions.go, *_test.go)
│   ├── telemetry/  (sanitize.go, store.go, github_issue.go, webhook.go, *_test.go)
│   ├── updater/    (semver.go, checker.go, downloader.go, *_test.go)
│   ├── scheduler/  (schedule.go, startup_windows.go, runner.go, *_test.go)
│   ├── api/        (server.go, middleware.go, routes_core.go, routes_tools.go, routes_system.go, *_test.go)
│   └── ui/         (embed.go, assets/index.html, assets/styles.css, assets/app.js, assets/i18n/{vi,en}.js, assets/views/*.js)
├── upstream/mole-windows/  (vendored tw93/mole windows branch + --recycle-json in cmd/analyze)
├── bridge/         (clean_bridge.ps1, uninstall_bridge.ps1, optimize_bridge.ps1, purge_bridge.ps1, installer_bridge.ps1, pick_folder.ps1)
└── scripts/        (generate-manifest.ps1, installer.iss, build-release.ps1, smoke-test-bridges.ps1)
```

---

### Task 1: Toolchain Setup, Project Scaffolding, Upstream Vendoring & Config Package

**Files:**
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\go.mod`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\build-config.json`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\internal\config\paths.go`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\internal\config\settings.go`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\internal\config\whitelist_io.go`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\internal\config\buildinfo.go`
- Create: `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\internal\config\config_test.go`
- Copy & Guard: `upstream\mole-windows\` (from downloaded `Mole-windows` archive, guarding `Main` with `if ($env:MOLE_LIBRARY_MODE -ne '1')` in `bin/{clean,uninstall,optimize,purge,installer}.ps1`)

**Interfaces:**
- Consumes: None (foundation task).
- Produces:
  - `config.Paths{ConfigDir, DesktopJSON, WhitelistTxt, PurgePathsTxt, OperationsLog, CleanListTxt, TelemetryJSONL, AppRoot, BinDir, EngineDir, BridgeDir, InstalledMarker string}` via `config.ResolvePaths(appRoot string) Paths`
  - `config.BuildInfo{Version, GitHubRepo, DefaultWebhookURL string}` via `config.GetBuildInfo() BuildInfo`
  - `config.DesktopSettings` struct (Language, Theme, MinimizeToTray, StartWithWindows, AutoElevateOnManualLaunch, AutoCheckUpdates, ScheduleEnabled, ScheduleFrequency, ScheduleWeekday, ScheduleTime, LastScheduledRun, LocalTelemetryEnabled, WebhookEnabled, WebhookURL) with `LoadSettings(path string) (DesktopSettings, error)` and `SaveSettings(path string, s DesktopSettings) error`
  - `ReadWhitelist(path string) ([]string, error)`, `WriteWhitelist(path string, entries []string) error` (UTF-8 BOM + trailing `\r\n`), `AppendWhitelist(path, entry string) error`
  - `ReadPurgePaths(path string) ([]string, error)`, `WritePurgePaths(path string, paths []string) error`

- [ ] **Step 1: Install missing build toolchains (Go 1.24+, `garble`, Inno Setup 6) and scaffold project directory**
  - Install via `winget install -e --id GoLang.Go` and `winget install -e --id JRSoftware.InnoSetup` (and `go install mvdan.cc/garble@latest` once Go is on PATH).
  - Create `C:\Users\Admin\.gemini\antigravity\scratch\mole-desktop\`, copy `Mole-windows` source into `upstream\mole-windows\`, copy `LICENSE`, copy design doc & plan into `docs\superpowers\specs\` and `docs\superpowers\plans\`, create `build-config.json` (`app_version: "1.0.0"`, `github_repo: ""`, `telemetry_webhook_url: ""`), initialize `go.mod` (`module mole-desktop`, `go 1.24`).
  - Guard `Main` invocations at the end of `upstream\mole-windows\bin\{clean,uninstall,optimize,purge,installer}.ps1` with `if ($env:MOLE_LIBRARY_MODE -ne '1') { ... }`.
  - Verify: `go version`, `garble version`, and `Test-Path` for `ISCC.exe` all succeed.

- [ ] **Step 2: Write failing unit tests in `internal\config\config_test.go`**

```go
func TestDefaultSettingsSafetyDefaults(t *testing.T) {
    // LoadSettings on missing file returns safe defaults:
    // Language="vi", Theme="dark", MinimizeToTray=true, AutoElevateOnManualLaunch=false,
    // ScheduleEnabled=false, LocalTelemetryEnabled=true, WebhookEnabled=false
}

func TestSettingsRoundTripAtomic(t *testing.T) {
    // SaveSettings then LoadSettings preserves every field cleanly
}

func TestWhitelistRoundTripUnicodeBOM(t *testing.T) {
    // WriteWhitelist with `C:\Users\Nguyễn Văn A\Tài liệu\*` and `# comment`
    // Assert raw bytes start with UTF-8 BOM (0xEF 0xBB 0xBF), end with '\n',
    // and ReadWhitelist returns exact entries without mojibake or leading BOM char.
}

func TestAppendWhitelistDeduplicatesCaseInsensitive(t *testing.T) {
    // Appending `c:\work\secret` when `C:\Work\Secret` exists does not duplicate
}
```

- [ ] **Step 3: Run tests to verify failure**
  - Run: `go test ./internal/config/... -v`
  - Expected: FAIL (package/symbols not defined).

- [ ] **Step 4: Implement `paths.go`, `settings.go`, `whitelist_io.go`, `buildinfo.go`**
  - `buildinfo.go` exposes package-level `var version, githubRepo, defaultWebhookURL` injectable via `-ldflags -X` with sensible fallbacks (`"1.0.0-dev"`, `""`, `""`).
  - `settings.go` uses atomic write (write `.tmp` + `os.Rename`) so `desktop.json` is never half-written.
  - `whitelist_io.go` always writes UTF-8 BOM (`[]byte{0xEF, 0xBB, 0xBF}`) and ensures trailing newline matching Mole CLI's contract.

- [ ] **Step 5: Run tests & verify PASS**
  - Run: `go test ./internal/config/... -v`
  - Expected: PASS (all 4 tests green).

- [ ] **Step 6: Initialize Git repo & commit**
  - Run `git init` (if git available, or skip if git not installed — check `git --version` first; if absent, install `Git.Git` via winget or track milestones via verified build snapshots).

---

### Task 2: Security Layer — SHA-256 Integrity Manifest & Go Whitelist Matcher

**Files:**
- Create: `internal\security\manifest.go`
- Create: `internal\security\manifest_release.go` (`//go:build !dev`)
- Create: `internal\security\manifest_dev.go` (`//go:build dev`)
- Create: `internal\security\manifest.json` (placeholder `{"files":{}}` populated by build script)
- Create: `internal\security\whitelist.go`
- Create: `internal\security\security_test.go`

**Interfaces:**
- Consumes: `config.ReadWhitelist`
- Produces:
  - `security.Manifest{GeneratedAt string, Files map[string]string}` (relative slash paths → lowercase hex SHA-256)
  - `security.Verifier` with `NewVerifier(appRoot string, manifest Manifest) *Verifier`, `VerifyFile(absPath string) error`, `VerifyAll() (IntegrityReport, error)`, `IntegrityReport{OK bool, DevBypass bool, CheckedCount int, Missing []string, Mismatched []string}`
  - `security.WhitelistMatcher` with `NewWhitelistMatcher(entries []string) *WhitelistMatcher`, `IsProtected(absPath string) (matched bool, reason string)` (matches exact path, case-insensitive wildcard `*`/`?`, ancestor protected, AND descendant protected so deleting a parent of a whitelisted path is blocked)

- [ ] **Step 1: Write failing tests in `internal\security\security_test.go`**

```go
func TestVerifierAcceptsMatchingFiles(t *testing.T) { ... }

func TestVerifierRejectsTamperedFile(t *testing.T) {
    // Flip 1 byte in a manifest-tracked .ps1 file; VerifyFile and VerifyAll MUST return error and report file in Mismatched
}

func TestVerifierRejectsUntrackedScript(t *testing.T) {
    // Calling VerifyFile on a path not present in Manifest returns error
}

func TestWhitelistExactAndWildcardCaseInsensitive(t *testing.T) {
    // Pattern `C:\Users\Admin\Cache\*` protects `c:\users\admin\cache\foo\bar.tmp`
}

func TestWhitelistBlocksParentOfProtectedChild(t *testing.T) {
    // Entry `D:\Work\Secret` blocks deleting `D:\Work` and `D:\Work\` (ancestor check)
    // Does NOT block sibling `D:\Work2` or `D:\Work\Public`
}

func TestWhitelistHandlesVietnamesePaths(t *testing.T) {
    // Entry `C:\Users\Nguyễn Văn A\Tài liệu` protects child `C:\Users\Nguyễn Văn A\Tài liệu\hợp đồng.docx` and blocks parent `C:\Users\Nguyễn Văn A`
}
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./internal/security/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `manifest.go`, `manifest_release.go`, `manifest_dev.go`, `manifest.json`, `whitelist.go`**
  - `manifest_release.go` embeds `manifest.json` via `//go:embed manifest.json` and sets `devBypassAllowed = false`.
  - `manifest_dev.go` sets `devBypassAllowed = true` when built with `-tags dev`.
  - `whitelist.go` normalizes Windows separators (`filepath.Clean`, lowercased), handles `*` and `?` wildcards (matching PowerShell `-like` semantics via regex compilation), checks exact/wildcard match, checks whether any ancestor of `absPath` is whitelisted, AND checks whether any literal-prefix whitelist entry is a strict descendant of `absPath`.

- [ ] **Step 4: Run tests to verify PASS**
  - Run: `go test ./internal/security/... -v`
  - Expected: PASS.

---

### Task 3: Upstream `cmd/analyze` `--recycle-json` Extension & `cmd/status` Build Verification

**Files:**
- Modify: `upstream\mole-windows\cmd\analyze\cli.go` (add `--recycle-json` flag)
- Modify: `upstream\mole-windows\cmd\analyze\main_windows.go` (dispatch `--recycle-json` before TUI)
- Create: `upstream\mole-windows\cmd\analyze\recycle_json.go`
- Create: `upstream\mole-windows\cmd\analyze\recycle_json_test.go`

**Interfaces:**
- Consumes: Upstream `recyclePathWithProgress`, `validateDeleteTarget`, `escapeNonASCII` in `cmd/analyze`.
- Produces:
  - CLI contract: `analyze.exe --recycle-json` reads `{"items":[{"path":"...","size":"..."}]}` from stdin, checks both Mole's `validateDeleteTarget` and `%USERPROFILE%\.config\mole\whitelist.txt` (exact/wildcard/ancestor/descendant), calls `recyclePathWithProgress` for allowed items (deepest paths first), and prints `{"results":[{"path":"...","status":"recycled|permanent_by_shell|blocked_whitelist|blocked_protected|not_found|error","error":"..."}]}` as ASCII-escaped JSON.

- [ ] **Step 1: Write failing tests in `upstream\mole-windows\cmd\analyze\recycle_json_test.go`**

```go
func TestRecycleJSONRecyclesValidPath(t *testing.T) {
    // Swap recycleItem mock, pass temp file path, verify status == "recycled"
}

func TestRecycleJSONRejectsWhitelistedAndAncestor(t *testing.T) {
    // Temp whitelist containing `<tmp>\work\secret`; request deleting `<tmp>\work\secret` AND `<tmp>\work`
    // Verify BOTH return status == "blocked_whitelist" and recycleItem mock is NEVER called
}

func TestRecycleJSONRejectsProtectedSystemPath(t *testing.T) {
    // Request deleting `C:\Windows`; verify status == "blocked_protected" and mock not called
}
```

- [ ] **Step 2: Run upstream analyze tests to verify failure**
  - Run (in `upstream\mole-windows`): `go test ./cmd/analyze/... -run TestRecycleJSON -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `--recycle-json` in `cli.go`, `main_windows.go`, `recycle_json.go`**
  - Keep all existing `cmd/analyze` CLI flags, JSON scan mode, and protection logic untouched.
  - Reuse the exact same Windows case-insensitive wildcard + ancestor/descendant whitelist logic reading `%USERPROFILE%\.config\mole\whitelist.txt` (with optional `MOLE_WHITELIST_PATH` env override for hermetic tests).

- [ ] **Step 4: Run full upstream Go test suite (`cmd/analyze` & `cmd/status`)**
  - Run (in `upstream\mole-windows`): `go test ./cmd/analyze/... ./cmd/status/...`
  - Expected: PASS (all upstream tests + new `TestRecycleJSON*` tests green).

---

### Task 4: Process & Async Job Manager (`internal/jobs`)

**Files:**
- Create: `internal\jobs\jobobject_windows.go`
- Create: `internal\jobs\runner.go`
- Create: `internal\jobs\manager.go`
- Create: `internal\jobs\jobs_test.go`

**Interfaces:**
- Consumes: `security.Verifier`
- Produces:
  - `jobs.JobKind` (`KindReadOnly`, `KindMutating`)
  - `jobs.JobState` (`StateRunning`, `StateCompleted`, `StateFailed`, `StateCancelled`, `StateCancelledRemaining`)
  - `jobs.Event{Type string, Message string, Data any, Timestamp string}`
  - `jobs.JobSnapshot{ID, Module string, Kind JobKind, State JobState, StartedAt, FinishedAt string, CancelRequested bool, Result any, Error string, Logs []Event}`
  - `jobs.Manager` with:
    - `NewManager(verifier *security.Verifier) *Manager`
    - `Start(module string, kind JobKind, fn func(ctx context.Context, cancelFile string, emit func(Event)) (any, error)) (*JobSnapshot, error)` (returns `ErrMutatingJobActive` if another `KindMutating` job is running)
    - `Cancel(jobID string) error` (hard-kills Win32 Job Object if `KindReadOnly`; writes sentinel `cancelFile` for cooperative cancellation if `KindMutating`)
    - `Subscribe(jobID string) (ch <-chan Event, replay []Event, unsub func())`
    - `ActiveMutating() *JobSnapshot`, `LastResult(module string) *JobSnapshot`, `Get(jobID string) *JobSnapshot`
    - `Shutdown()` (closes all read-only Win32 Job Objects cleanly)
  - `jobs.RunHiddenCommand(ctx context.Context, useJobObject bool, exe string, args []string, stdin []byte, env []string, onLine func(string)) (stdout []byte, stderr []byte, exitCode int, err error)`

- [ ] **Step 1: Write failing tests in `internal\jobs\jobs_test.go`**

```go
func TestJobManagerMutatingLockBlocksConcurrentMutating(t *testing.T) {
    // Start mutating job A; starting mutating job B fails with ErrMutatingJobActive;
    // starting read-only job C succeeds concurrently.
}

func TestJobManagerCooperativeCancelAndMutatingLock(t *testing.T) {
    // Start mutating job that checks cancelFile between step 1 and step 2;
    // Call Cancel(id) during step 1 -> ctx is NOT cancelled mid-step, cancelFile IS created,
    // job finishes step 1 cleanly, skips step 2, ends in StateCancelledRemaining,
    // and LastResult(module) remains readable across "tab switches".
}

func TestJobManagerReadOnlyHardCancelViaJobObject(t *testing.T) {
    // Spawn a real read-only powershell sleep process via RunHiddenCommand(useJobObject=true);
    // Cancel job -> returns within <2s with process terminated cleanly.
}
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./internal/jobs/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `jobobject_windows.go`, `runner.go`, `manager.go`**
  - `jobobject_windows.go` wraps `CreateJobObjectW`, `SetInformationJobObject` (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), `AssignProcessToJobObject`, `TerminateJobObject`, `CloseHandle` using `golang.org/x/sys/windows`.
  - `runner.go` always sets `SysProcAttr{CreationFlags: 0x08000000}` (`CREATE_NO_WINDOW`) and never opens a visible console.

- [ ] **Step 4: Run tests to verify PASS**
  - Run: `go test ./internal/jobs/... -v`
  - Expected: PASS.

---

### Task 5: PowerShell JSON Bridge Scripts (`bridge/*.ps1`) & Mole Go Adapters (`internal/mole`)

**Files:**
- Create: `bridge\clean_bridge.ps1`
- Create: `bridge\uninstall_bridge.ps1`
- Create: `bridge\optimize_bridge.ps1`
- Create: `bridge\purge_bridge.ps1`
- Create: `bridge\installer_bridge.ps1`
- Create: `bridge\pick_folder.ps1`
- Create: `scripts\smoke-test-bridges.ps1`
- Create: `internal\mole\service.go` (shared verified PowerShell/binary invoker + structured NDJSON event parser)
- Create: `internal\mole\status.go` (`status.exe --watch --interval=1s` SSE stream + `--json`)
- Create: `internal\mole\analyze.go` (`analyze.exe --json` + `--recycle-json` + `RevealInExplorer`)
- Create: `internal\mole\clean.go`, `uninstall.go`, `optimize.go`, `purge.go`, `installer.go`, `history.go`
- Create: `internal\mole\mole_test.go`

**Interfaces:**
- Consumes: `config.Paths`, `security.Verifier`, `security.WhitelistMatcher`, `jobs.RunHiddenCommand`
- Produces:
  - Bridge NDJSON protocol: each bridge writes UTF-8 JSON lines prefixed with `@@MOLE_EVENT@@{...}` for streaming progress and a final `@@MOLE_RESULT@@{...}` object; checks `-CancelFile` between every category/app/task/project/installer.
  - `mole.Service` methods:
    - `StreamStatus(ctx context.Context, interval string, onSnapshot func(json.RawMessage)) error`
    - `AnalyzeOverview(ctx context.Context) (AnalyzeReport, error)` / `AnalyzePath(ctx context.Context, path string) (AnalyzeReport, error)` / `AnalyzeRecycle(ctx context.Context, items []RecycleItem) ([]RecycleResult, error)` / `RevealInExplorer(path string) error`
    - `Clean(ctx context.Context, opts CleanOptions, cancelFile string, emit func(jobs.Event)) (CleanResult, error)`
    - `ListApps(ctx context.Context, rescan bool) ([]InstalledApp, error)` / `UninstallApps(ctx context.Context, keys []string, cancelFile string, emit func(jobs.Event)) (UninstallResult, error)`
    - `Optimize(ctx context.Context, opts OptimizeOptions, cancelFile string, emit func(jobs.Event)) (OptimizeResult, error)`
    - `PurgeScan(ctx context.Context) (PurgeScanResult, error)` / `PurgeRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (PurgeRemoveResult, error)`
    - `InstallerScan(ctx context.Context) (InstallerScanResult, error)` / `InstallerRemove(ctx context.Context, paths []string, cancelFile string, emit func(jobs.Event)) (InstallerRemoveResult, error)`
    - `History(ctx context.Context, limit int) (json.RawMessage, error)`
    - `PickFolder(ctx context.Context, title string) (string, error)`

- [ ] **Step 1: Write bridge scripts (`bridge\*.ps1`)**
  - Every bridge sets `$env:MOLE_LIBRARY_MODE = '1'` and `[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)`, dot-sources upstream `lib\core\*.ps1` + module scripts, checks `if ($CancelFile -and (Test-Path $CancelFile))` between each step, and emits ASCII-escaped JSON (`ConvertTo-MoleSafeJson`) so Vietnamese names never corrupt.
  - `clean_bridge.ps1`: accepts `-Categories` (`user,browsers,apps_cache,dev,apps,game_media,gpu_shaders,system`), `-DryRun`, `-CancelFile`; preserves `$script:MoleCleanPathGuard = $true` and reads `clean-list.txt` into structured category items.
  - `uninstall_bridge.ps1`: `-Action list [-Rescan]` calls `Get-InstalledApplications` + `Get-UninstallMethodDescription`; `-Action uninstall -KeysFile <json>` runs `Uninstall-SelectedApps` one app at a time checking `-CancelFile` between apps and reporting partial leftover Admin-required failures explicitly.
  - `optimize_bridge.ps1`: accepts `-Tasks` (`health,disk_health,disk_optimize,dns,network,startup,windows_update,dism,sfc`), `-DryRun`, `-CancelFile`; runs `Test-DiskHealth` before `Optimize-DiskDrive`; never prompts `Read-Host`.
  - `purge_bridge.ps1`: `-Action scan` calls `Find-Projects` & `Find-ProjectArtifacts`; `-Action remove -PathsFile <json>` removes selected artifact paths safely via upstream `Remove-ProjectArtifacts` checking `-CancelFile`.
  - `installer_bridge.ps1`: `-Action scan` calls `Find-DownloadedInstallers`; `-Action remove -PathsFile <json>` moves chosen verified `.msi` files to Recycle Bin via upstream `Remove-DownloadedInstallers`.
  - `pick_folder.ps1`: STA PowerShell `System.Windows.Forms.FolderBrowserDialog` returning JSON `{path, cancelled}`.

- [ ] **Step 2: Write failing Go adapter unit tests in `internal\mole\mole_test.go`**

```go
func TestParseBridgeStreamEventsAndResult(t *testing.T) {
    // Feed mixed stdout noise, @@MOLE_EVENT@@ lines, and @@MOLE_RESULT@@ JSON with Unicode Vietnamese paths;
    // verify events emitted in order and final struct decoded cleanly.
}

func TestServiceRefusesExecutionOnIntegrityFailure(t *testing.T) {
    // With a strict Verifier missing a script hash, Clean/History/Analyze return integrity error without spawning process.
}

func TestAnalyzeReportMarksWhitelistedEntries(t *testing.T) {
    // AnalyzePath/AnalyzeOverview annotates entries matching WhitelistMatcher with Whitelisted: true.
}
```

- [ ] **Step 3: Run tests to verify failure**
  - Run: `go test ./internal/mole/... -v`
  - Expected: FAIL.

- [ ] **Step 4: Implement `internal\mole\*.go` adapters**
  - Every adapter calls `s.verifier.VerifyFile(...)` before launching any binary or script.
  - `AnalyzeOverview`/`AnalyzePath` annotate every entry with `Whitelisted: matcher.IsProtected(entry.Path)` so the UI can lock checkboxes and show "Đang bảo vệ" badges.

- [ ] **Step 5: Run Go unit tests & PowerShell dry-run smoke test (`scripts\smoke-test-bridges.ps1`)**
  - Run: `go test ./internal/mole/... -v`
  - Run: `powershell -ExecutionPolicy Bypass -File .\scripts\smoke-test-bridges.ps1` (runs `clean_bridge.ps1 -DryRun`, `uninstall_bridge.ps1 -Action list`, `optimize_bridge.ps1 -DryRun`, `purge_bridge.ps1 -Action scan`, `installer_bridge.ps1 -Action scan`, and `history.ps1 -Json` — asserts valid JSON with zero file mutations).
  - Expected: PASS for all Go tests and all 6 read-only bridge checks.

---

### Task 6: Privacy-First Telemetry (`internal/telemetry`) & GitHub Releases Auto-Updater (`internal/updater`)

**Files:**
- Create: `internal\telemetry\sanitize.go`
- Create: `internal\telemetry\store.go`
- Create: `internal\telemetry\github_issue.go`
- Create: `internal\telemetry\webhook.go`
- Create: `internal\telemetry\telemetry_test.go`
- Create: `internal\updater\semver.go`
- Create: `internal\updater\checker.go`
- Create: `internal\updater\downloader.go`
- Create: `internal\updater\updater_test.go`

**Interfaces:**
- Consumes: `config.DesktopSettings`, `config.BuildInfo`, `config.Paths`
- Produces:
  - `telemetry.Tracker` with `Record(eventType, feature string, bytesFreed int64, errMsg string)`, `Summary() TelemetrySummary`, `RecentErrors(limit int) []Event`, `Clear() error`, `BuildGitHubIssueURL(repo, appVersion string) string`
  - `updater.Updater` with `IsInstalledMode() bool`, `CheckLatest(ctx context.Context) (UpdateCheckResult, error)`, `DownloadAndVerify(ctx context.Context, info UpdateCheckResult, onProgress func(int64, int64)) (installerPath string, err error)`, `LaunchSilentUpdate(installerPath string) error`

- [ ] **Step 1: Write failing tests in `telemetry_test.go` and `updater_test.go`**

```go
// telemetry_test.go
func TestSanitizeStripsUserProfileAndHostname(t *testing.T) {
    // Replaces `%USERPROFILE%` (including Unicode username) -> `<USER>` and hostname -> `<HOST>`
}

func TestStoreRotatesAtLimitAndRespectsDisabledFlag(t *testing.T) { ... }

func TestWebhookNeverSendsWhenOptInDisabled(t *testing.T) {
    // Even with a valid httptest HTTPS/URL configured, WebhookEnabled=false sends 0 HTTP requests
}

func TestBuildGitHubIssueURLContainsSanitizedInfoOnly(t *testing.T) { ... }

// updater_test.go
func TestSemverRejectsDowngradeAndEqualVersion(t *testing.T) { ... }

func TestUpdaterRejectsUntrustedRedirectHost(t *testing.T) {
    // Redirecting to https://evil.example.com/Setup.exe fails immediately;
    // Allowlist permits ONLY github.com, objects.githubusercontent.com, release-assets.githubusercontent.com over HTTPS.
}

func TestUpdaterDeletesFileOnChecksumMismatch(t *testing.T) {
    // Serve valid installer bytes + mismatched checksums.txt -> returns error and temp file is deleted from disk.
}

func TestUpdaterPortableModeReportsNotifyOnly(t *testing.T) {
    // Without .installed marker, IsInstalledMode() == false and DownloadAndVerify refuses silent installer migration.
}
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./internal/telemetry/... ./internal/updater/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `internal\telemetry\*` and `internal\updater\*`**
  - `telemetry/store.go`: rotates `telemetry.jsonl` when exceeding 2 MB or 2,000 lines.
  - `updater/downloader.go`: custom `http.Client{CheckRedirect: ...}` validating every hop against exact HTTPS allowlist (`github.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com`), streaming SHA-256 verification against `checksums.txt`, immediate `os.Remove` on any error.

- [ ] **Step 4: Run tests to verify PASS**
  - Run: `go test ./internal/telemetry/... ./internal/updater/... -v`
  - Expected: PASS.

---

### Task 7: Safe Background Scheduler (`internal/scheduler`) & Startup Manager

**Files:**
- Create: `internal\scheduler\schedule.go`
- Create: `internal\scheduler\startup_windows.go`
- Create: `internal\scheduler\runner.go`
- Create: `internal\scheduler\scheduler_test.go`

**Interfaces:**
- Consumes: `config.DesktopSettings`, `jobs.Manager`, `mole.Service`, `telemetry.Tracker`
- Produces:
  - `scheduler.ComputeNextRun(s config.DesktopSettings, now time.Time) (next time.Time, dueCatchUp bool)`
  - `scheduler.SetStartWithWindows(enabled bool, exePath string) error` / `GetStartWithWindows() (bool, error)` (reads/writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MoleDesktop` = `"<exe>" --minimized`)
  - `scheduler.Runner` with `NewRunner(...) *Runner`, `Start(ctx context.Context)`, `Reload(s config.DesktopSettings)`, `Status() ScheduleStatus{Enabled, Paused bool, NextRun, LastRun string}`, `SetPaused(bool)`

- [ ] **Step 1: Write failing tests in `internal\scheduler\scheduler_test.go`**

```go
func TestComputeNextRunDailyAndWeekly(t *testing.T) { ... }

func TestComputeNextRunMissedWindowTriggersCatchUpOnce(t *testing.T) {
    // LastScheduledRun was 2 days ago on a daily schedule -> dueCatchUp == true (scheduled after +5m startup grace)
}

func TestRunnerDefersWhenMutatingJobActive(t *testing.T) {
    // If jobs.Manager has an active mutating job when schedule fires, runner defers by 10m instead of failing or colliding
}

func TestRunnerOnlyExecutesSafeUserClean(t *testing.T) {
    // Verify scheduled run invokes Clean with System=false, GameMedia=false, GpuShaders=false, DryRun=false
    // and never runs when isAdmin == true
}
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./internal/scheduler/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `schedule.go`, `startup_windows.go`, `runner.go`**
  - `startup_windows.go` uses `golang.org/x/sys/windows/registry` on `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
  - `runner.go` polls every 60s, never runs in elevated Admin mode, respects `Paused`, updates `LastScheduledRun` in `desktop.json`, records telemetry, and invokes tray notification callback with formatted freed size.

- [ ] **Step 4: Run tests to verify PASS**
  - Run: `go test ./internal/scheduler/... -v`
  - Expected: PASS.

---

### Task 8: Authenticated Local HTTP & SSE API Server (`internal/api`)

**Files:**
- Create: `internal\api\middleware.go`
- Create: `internal\api\server.go`
- Create: `internal\api\routes_core.go` (app info, relaunch-admin, settings, whitelist, history, security status, pick-folder)
- Create: `internal\api\routes_tools.go` (status SSE, analyze/recycle/reveal, clean, uninstall, optimize, purge, installer, jobs list/stream/cancel)
- Create: `internal\api\routes_system.go` (scheduler pause/status, updater check/download/apply, telemetry summary/clear/issue-url)
- Create: `internal\api\api_test.go`

**Interfaces:**
- Consumes: `config`, `security`, `jobs`, `mole`, `telemetry`, `updater`, `scheduler`, `ui.Assets` (embedded FS)
- Produces:
  - `api.Server` with `NewServer(deps Deps) (*Server, error)`, `Start() (url string, token string, err error)`, `Shutdown(ctx context.Context) error`
  - Complete REST + SSE endpoints under `/api/*` protected by 32-byte random token (`X-Mole-Token` or `?token=` for SSE), `Origin`/`Host` guard, and strict CSP headers.

- [ ] **Step 1: Write failing tests in `internal\api\api_test.go`**

```go
func TestAuthMiddlewareRejectsMissingOrWrongToken(t *testing.T) {
    // GET/POST /api/app/info without token or with wrong token -> 401 Unauthorized
}

func TestAuthMiddlewareRejectsCrossOriginRequest(t *testing.T) {
    // Valid token + `Origin: https://evil.com` -> 403 Forbidden
}

func TestCSPAndNoSniffHeadersPresentOnIndex(t *testing.T) { ... }

func TestAdminRestrictedCleanRejectedInUserMode(t *testing.T) {
    // POST /api/clean with system:true when isAdmin==false -> 403 with error code "admin_required"
}

func TestSettingsAndWhitelistEndpointsRoundTrip(t *testing.T) { ... }
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./internal/api/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `middleware.go`, `server.go`, `routes_*.go`**
  - `Start()` listens on `127.0.0.1:0` and generates a 32-byte `crypto/rand` hex token.
  - `POST /api/app/relaunch-admin` invokes injected `relaunchAdminFn(tab string) error` callback provided by `cmd/mole-desktop`.
  - SSE endpoints (`/api/status/stream`, `/api/jobs/{id}/stream`) set `Content-Type: text/event-stream`, `Cache-Control: no-cache`, flush after every event, and clean up subscriptions on `r.Context().Done()`.

- [ ] **Step 4: Run tests to verify PASS**
  - Run: `go test ./internal/api/... -v`
  - Expected: PASS.

---

### Task 9: Embedded Bilingual Frontend SPA (`internal/ui`)

**Files:**
- Create: `internal\ui\embed.go` (`//go:embed all:assets`)
- Create: `internal\ui\assets\index.html`
- Create: `internal\ui\assets\styles.css` (Fluent-inspired Dark & Light themes, Mole purple `#7C3AED`/`#8B5CF6`, responsive cards, proportional disk bars, modals, badges, Admin-session banner)
- Create: `internal\ui\assets\i18n\vi.js` & `internal\ui\assets\i18n\en.js`
- Create: `internal\ui\assets\api.js` (reads & strips `?token=` via `history.replaceState`, authenticated `fetch` + SSE client, global frontend store preserving preview results across tab switches)
- Create: `internal\ui\assets\app.js` (router, sidebar, header controls, active mutating-job banner with cooperative Cancel button, reusable Confirmation Modal, Admin Elevation trigger preserving `--tab`, supports `window.__moleNavigate(tab, action)` invoked by tray *"Quét dọn nhanh (Xem trước)"*)
- Create: `internal\ui\assets\views\status.js` (Health gauge SVG, 60s sparklines, CPU/RAM/Disk/Network/Battery cards, Top Processes table)
- Create: `internal\ui\assets\views\clean.js` (Category toggles, Admin-locked System option, Dry-Run preview, expandable `clean-list.txt` with per-path Whitelist button, permanent-delete confirm + live SSE stream)
- Create: `internal\ui\assets\views\uninstall.js` (Search/filter/sort, rescan, confirm modal with method + save-data warning, non-Admin leftover notice + partial-success banner)
- Create: `internal\ui\assets\views\analyze.js` (Overview drives + insights, breadcrumb drill-down, proportional bars, Largest Files tab, Reveal in Explorer, Add to Whitelist, locked Protected/Whitelisted checkboxes, Recycle Bin multi-delete confirm)
- Create: `internal\ui\assets\views\optimize.js` (Health summary, Admin-locked tasks, SFC/DISM unchecked by default, Dry-Run + Run live step log, Startup Programs viewer)
- Create: `internal\ui\assets\views\purge.js` (`purge_paths.txt` manager with native folder picker, project/artifact list unselected by default, permanent-delete confirm)
- Create: `internal\ui\assets\views\installer.js` (Downloads `.msi` >=14d list unselected by default, Recycle Bin confirm)
- Create: `internal\ui\assets\views\whitelist_history.js` (Whitelist editor with native folder/file picker & wildcard input + History filterable operations table)
- Create: `internal\ui\assets\views\settings.js` (VN/EN, Dark/Light, Tray/Startup, Schedule editor, On-demand Admin toggle, GitHub Releases Updater card [installed 1-click vs portable notify-only], Telemetry summary + local/webhook opt-in toggles + 1-click GitHub Issue button, SHA-256 Integrity badge)
- Create: `internal\ui\ui_test.go`

**Interfaces:**
- Consumes: All `/api/*` endpoints from Task 8.
- Produces:
  - `ui.Assets` (`embed.FS`) served by `api.Server`.
  - Global JS hook `window.__moleNavigate(tab, autoAction)` callable from Go WebView2 `Eval()` when System Tray activates *"Quét dọn nhanh (Xem trước)"*.

- [ ] **Step 1: Write failing asset embedding & i18n parity test in `internal\ui\ui_test.go`**

```go
func TestEmbeddedAssetsCompleteAndValid(t *testing.T) {
    // Assert index.html, styles.css, app.js, api.js, i18n/vi.js, i18n/en.js, and all 9 views exist in ui.Assets
}

func TestI18nVietnameseAndEnglishKeysMatch(t *testing.T) {
    // Parse keys from vi.js and en.js; assert identical key sets (zero missing translations)
}
```

- [ ] **Step 2: Run test to verify failure**
  - Run: `go test ./internal/ui/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `embed.go`, CSS, i18n, `api.js`, `app.js`, and all 9 view modules**
  - Ensure zero external CDN fonts/scripts (100% offline/self-contained, compliant with strict CSP `default-src 'self'`).
  - Ensure all checkboxes in `Purge`, `Installer`, and `Analyze` start unselected; `SFC`/`DISM` start unchecked; Admin-required checkboxes in `Clean`/`Optimize` are disabled with inline 1-click **"Mở lại với quyền Admin"** button when `!state.appInfo.is_admin`.
  - Ensure `Clean` and `Purge` confirmation dialogs explicitly state **Xóa vĩnh viễn / Permanent deletion**, while `Analyze` and `Installer` explicitly state **Thùng rác / Recycle Bin**.

- [ ] **Step 4: Run tests & verify JS syntax across all embedded `.js` files**
  - Run: `go test ./internal/ui/... -v`
  - Expected: PASS.

---

### Task 10: Native Windows Desktop Shell (`cmd/mole-desktop`) — WebView2, Single-Instance, System Tray & UAC Elevation

**Files:**
- Create: `cmd\mole-desktop\main.go`
- Create: `cmd\mole-desktop\elevate_windows.go`
- Create: `cmd\mole-desktop\single_instance_windows.go`
- Create: `cmd\mole-desktop\tray_windows.go`
- Create: `cmd\mole-desktop\app_icon.ico` (converted from `upstream\mole-windows\docs\img\mole-logo.png` via Python Pillow/struct ICO writer) + `.syso` resource generator
- Create: `cmd\mole-desktop\shell_test.go`

**Interfaces:**
- Consumes: `config`, `security`, `jobs`, `mole`, `telemetry`, `updater`, `scheduler`, `api`, `ui`
- Produces:
  - `MoleDesktop.exe` supporting CLI flags `--tab=<slug>`, `--minimized`, `--elevating` (waits up to 5s for previous instance mutex release).
  - Pure-Go Win32 System Tray (`Shell_NotifyIconW`, User Mode only) with context menu: *Mở Mole Desktop*, *Quét dọn nhanh (Xem trước)*, *Lịch tự động (trạng thái + Tạm dừng/Bật)*, *Thoát hoàn toàn*.
  - Native Windows MessageBox fallbacks for: (a) missing WebView2 Runtime (with official Microsoft download URL), (b) closing window/exiting while a mutating job is active, (c) SHA-256 integrity verification failure on startup.

- [ ] **Step 1: Write failing unit tests in `cmd\mole-desktop\shell_test.go`**

```go
func TestParseLaunchFlags(t *testing.T) {
    // --tab=clean --minimized --elevating parsed accurately; unknown tab falls back to "status"
}

func TestSingleInstanceMutexAcquisitionAndRelease(t *testing.T) {
    // Second acquire fails while first holds named mutex; succeeds after first calls Release() (simulating elevation handoff)
}

func TestClosePolicyAdminAlwaysExits(t *testing.T) {
    // shouldMinimizeOnClose(isAdmin=true, minimizeSetting=true) == false
    // shouldMinimizeOnClose(isAdmin=false, minimizeSetting=true) == true
}
```

- [ ] **Step 2: Run tests to verify failure**
  - Run: `go test ./cmd/mole-desktop/... -v`
  - Expected: FAIL.

- [ ] **Step 3: Implement `main.go`, `elevate_windows.go`, `single_instance_windows.go`, `tray_windows.go`, and generate `app_icon.ico`**
  - Add `github.com/jchv/go-webview2` to `go.mod` (`CGO_ENABLED=0`).
  - Subclass the WebView2 top-level `HWND` via `SetWindowLongPtrW(GWLP_WNDPROC)` to intercept `WM_CLOSE` (if mutating job active → native Yes/No confirmation; else if `shouldMinimizeOnClose` → `ShowWindow(SW_HIDE)` + first-time balloon notification; else quit cleanly), `WM_QUERYENDSESSION`, and the custom registered single-instance wake message.
  - On Admin relaunch: release Named Mutex, call `ShellExecuteW(0, "runas", exePath, "--elevating --tab=<tab>", ...)`; if UAC accepted, exit User Mode instance cleanly; if UAC cancelled (`ERROR_CANCELLED`), re-acquire mutex and stay running.
  - In Admin mode: skip Tray registration, skip Scheduler start, disable silent update launch, and exit completely on `WM_CLOSE`.

- [ ] **Step 4: Run tests & compile dev binary**
  - Run: `go test ./...`
  - Run: `CGO_ENABLED=0 go build -tags dev -ldflags="-H=windowsgui" -o dist\dev\MoleDesktop.exe .\cmd\mole-desktop`
  - Expected: All Go tests PASS and `MoleDesktop.exe` builds cleanly with zero CGO errors.

---

### Task 11: Release Build Pipeline (`garble` + SHA-256 Manifest + Inno Setup + Portable ZIP) & End-to-End Verification

**Files:**
- Create: `scripts\generate-manifest.ps1`
- Create: `scripts\installer.iss`
- Create: `scripts\build-release.ps1`
- Create: `README.md` (Vietnamese + English build instructions, GitHub Releases setup guide, SmartScreen note for friends, GPL-3.0 notice)

**Interfaces:**
- Consumes: All packages from Tasks 1–10 + `build-config.json`
- Produces:
  - `dist\MoleDesktop\` (complete portable folder: `MoleDesktop.exe`, `bin\analyze.exe`, `bin\status.exe`, `engine\`, `LICENSE`, `README.txt`)
  - `dist\MoleDesktop-win64.zip`
  - `dist\MoleDesktop-Setup.exe` (Inno Setup per-user installer writing `.installed` marker, bilingual VN/EN UI, Desktop & Start Menu shortcuts, Windows Apps & Features uninstaller, optional Start with Windows `--minimized`)
  - `dist\checksums.txt` (SHA-256 for `MoleDesktop-Setup.exe` and `MoleDesktop-win64.zip`)

- [ ] **Step 1: Create `scripts\generate-manifest.ps1`, `scripts\installer.iss`, `scripts\build-release.ps1`, and `README.md`**
  - `build-release.ps1` executes the strict 2-phase release pipeline:
    1. Reads `build-config.json` (`app_version`, `github_repo`, `telemetry_webhook_url`).
    2. Compiles `bin\analyze.exe` and `bin\status.exe` from `upstream\mole-windows` using `garble -literals -tiny build -ldflags="-s -w"` (or `go build` when `-Dev` is passed).
    3. Stages `engine\bin\`, `engine\lib\`, `engine\bridge\` into `dist\MoleDesktop\engine\`.
    4. Runs `scripts\generate-manifest.ps1` to hash every file in `dist\MoleDesktop\bin\` and `dist\MoleDesktop\engine\` into `internal\security\manifest.json`.
    5. Compiles `dist\MoleDesktop\MoleDesktop.exe` using `garble -literals -tiny build -ldflags="-H=windowsgui -s -w -X mole-desktop/internal/config.version=... -X ..."` (embedding the freshly generated `manifest.json` + `.syso` app icon).
    6. Packages `dist\MoleDesktop-win64.zip`, compiles `dist\MoleDesktop-Setup.exe` via `ISCC.exe scripts\installer.iss`, and writes `dist\checksums.txt`.

- [ ] **Step 2: Run full test suite & PowerShell smoke tests**
  - Run: `go test ./...`
  - Run (in `upstream\mole-windows`): `go test ./cmd/analyze/... ./cmd/status/...`
  - Run: `powershell -ExecutionPolicy Bypass -File .\scripts\smoke-test-bridges.ps1`
  - Expected: 100% PASS.

- [ ] **Step 3: Execute full release build (`garble` + manifest + Inno Setup + ZIP + checksums)**
  - Run: `powershell -ExecutionPolicy Bypass -File .\scripts\build-release.ps1`
  - Verify `dist\MoleDesktop\MoleDesktop.exe`, `dist\MoleDesktop\bin\analyze.exe`, `dist\MoleDesktop\bin\status.exe`, `dist\MoleDesktop-win64.zip`, `dist\MoleDesktop-Setup.exe`, and `dist\checksums.txt` all exist, and verify SHA-256 hashes match `checksums.txt`.

- [ ] **Step 4: Live launch & integrity verification of the release `MoleDesktop.exe`**
  - Launch `dist\MoleDesktop\MoleDesktop.exe` briefly (with a test/health check or observable process startup verification), verify:
    - Process starts cleanly with zero console window and passes embedded SHA-256 integrity verification.
    - Tampering check (on a temp copy of `dist\MoleDesktop\`): modifying 1 byte of a bridge script causes `MoleDesktop.exe` to refuse execution.
  - Expected: All verification checks PASS.

---

## Self-Review Checklist (Completed)

- **Spec coverage:** Every requirement in `mole-desktop-design.md` (all 7 Mole modules, History, Whitelist + Analyze ancestor/descendant blocking, Pure Go + WebView2 + `garble`, embedded SHA-256 manifest, System Tray + Single-Instance + Admin lifecycle, safe User-level Scheduler + `HKCU\Run`, GitHub Releases Auto-Updater with 3-host CDN allowlist & Portable notify-only mode, Privacy-First Telemetry + opt-in Webhook + GitHub Issue URL, Inno Setup + Portable ZIP + `checksums.txt`) maps to an explicit task.
- **Type & interface consistency:** Checked `config.Paths`, `config.DesktopSettings`, `security.Verifier`, `security.WhitelistMatcher`, `jobs.Manager`, `mole.Service`, `telemetry.Tracker`, `updater.Updater`, `scheduler.Runner`, and `api.Server` signatures across all 11 tasks.
- **Review Focus coverage:** All 5 high-risk edge cases (Unicode paths, whitelisted parent blocking in Analyze, untrusted update redirect & bad SHA-256, 1-byte tampered script, tab-switching & cooperative cancel) have explicit named tests in Tasks 1, 2, 3, 4, 5, and 6.

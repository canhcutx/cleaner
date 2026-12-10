package security

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"mole-desktop/internal/config"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeTestFile(t *testing.T, root, rel string, content []byte) string {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", fullPath, err)
	}
	if err := os.WriteFile(fullPath, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", fullPath, err)
	}
	return fullPath
}

func TestVerifierAcceptsMatchingFiles(t *testing.T) {
	root := t.TempDir()
	scriptBytes := []byte("Write-Output 'ok'\r\n")
	binBytes := []byte{0x4d, 0x5a, 0x90, 0x00, 0x01, 0x02}

	scriptPath := writeTestFile(t, root, "engine/bridge/clean_bridge.ps1", scriptBytes)
	binPath := writeTestFile(t, root, "bin/analyze.exe", binBytes)

	manifest := Manifest{
		GeneratedAt: "2026-12-10T00:00:00Z",
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex(scriptBytes),
			"bin/analyze.exe":                sha256Hex(binBytes),
		},
	}

	v := NewVerifier(root, manifest)
	if err := v.VerifyFile(scriptPath); err != nil {
		t.Fatalf("VerifyFile(script) failed: %v", err)
	}
	if err := v.VerifyFile(binPath); err != nil {
		t.Fatalf("VerifyFile(bin) failed: %v", err)
	}

	report, err := v.VerifyAll()
	if err != nil {
		t.Fatalf("VerifyAll failed: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected report.OK = true, got false (missing=%v mismatched=%v)", report.Missing, report.Mismatched)
	}
	if report.DevBypass {
		t.Fatalf("expected report.DevBypass = false")
	}
	if report.CheckedCount != 2 {
		t.Fatalf("expected CheckedCount = 2, got %d", report.CheckedCount)
	}
}

func TestVerifierRejectsTamperedFile(t *testing.T) {
	root := t.TempDir()
	origBytes := []byte("Write-Output 'clean'\r\n")
	scriptPath := writeTestFile(t, root, "engine/bridge/clean_bridge.ps1", origBytes)

	manifest := Manifest{
		GeneratedAt: "2026-12-10T00:00:00Z",
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex(origBytes),
		},
	}

	// Flip 1 byte in the manifest-tracked .ps1 file.
	tampered := append([]byte(nil), origBytes...)
	tampered[0] ^= 0x01
	if err := os.WriteFile(scriptPath, tampered, 0o644); err != nil {
		t.Fatalf("overwrite tampered file: %v", err)
	}

	v := NewVerifier(root, manifest)
	if err := v.VerifyFile(scriptPath); err == nil {
		t.Fatalf("expected VerifyFile to fail on 1-byte tampered file, got nil")
	}

	report, err := v.VerifyAll()
	if err == nil {
		t.Fatalf("expected VerifyAll to return error on tampered file, got nil")
	}
	if report.OK {
		t.Fatalf("expected report.OK = false on tampered file")
	}
	if len(report.Mismatched) != 1 || report.Mismatched[0] != "engine/bridge/clean_bridge.ps1" {
		t.Fatalf("expected Mismatched=[engine/bridge/clean_bridge.ps1], got %v", report.Mismatched)
	}
}

func TestVerifierRejectsUntrackedScript(t *testing.T) {
	root := t.TempDir()
	trackedBytes := []byte("Write-Output 'tracked'\r\n")
	writeTestFile(t, root, "engine/bridge/clean_bridge.ps1", trackedBytes)
	untrackedPath := writeTestFile(t, root, "engine/bridge/evil.ps1", []byte("Write-Output 'evil'\r\n"))

	manifest := Manifest{
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex(trackedBytes),
		},
	}

	v := NewVerifier(root, manifest)
	if err := v.VerifyFile(untrackedPath); err == nil {
		t.Fatalf("expected VerifyFile on untracked script to fail, got nil")
	}

	outsideDir := t.TempDir()
	outsidePath := writeTestFile(t, outsideDir, "outside.ps1", trackedBytes)
	if err := v.VerifyFile(outsidePath); err == nil {
		t.Fatalf("expected VerifyFile on path outside appRoot to fail, got nil")
	}
}

func TestVerifierRejectsMissingFile(t *testing.T) {
	root := t.TempDir()
	manifest := Manifest{
		Files: map[string]string{
			"bin/status.exe": sha256Hex([]byte("status")),
		},
	}

	v := NewVerifier(root, manifest)
	if err := v.VerifyFile(filepath.Join(root, "bin", "status.exe")); err == nil {
		t.Fatalf("expected VerifyFile on missing file to fail, got nil")
	}

	report, err := v.VerifyAll()
	if err == nil {
		t.Fatalf("expected VerifyAll on missing file to fail, got nil")
	}
	if report.OK {
		t.Fatalf("expected report.OK = false")
	}
	if len(report.Missing) != 1 || report.Missing[0] != "bin/status.exe" {
		t.Fatalf("expected Missing=[bin/status.exe], got %v", report.Missing)
	}
}

func TestNewVerifierFromEmbeddedRespectsBuildMode(t *testing.T) {
	root := t.TempDir()
	scriptPath := writeTestFile(t, root, "engine/bridge/clean_bridge.ps1", []byte("Write-Output 'dev'\r\n"))

	v, err := NewVerifierFromEmbedded(root)
	if err != nil {
		t.Fatalf("NewVerifierFromEmbedded failed: %v", err)
	}

	report, err := v.VerifyAll()
	if IsDevBuild() {
		if err != nil {
			t.Fatalf("expected dev build embedded VerifyAll to succeed, got %v", err)
		}
		if !report.OK || !report.DevBypass {
			t.Fatalf("expected OK=true and DevBypass=true in dev build, got %+v", report)
		}
		if err := v.VerifyFile(scriptPath); err != nil {
			t.Fatalf("expected dev build VerifyFile for existing file to pass, got %v", err)
		}
		if err := v.VerifyFile(filepath.Join(root, "engine", "missing.ps1")); err == nil {
			t.Fatalf("expected dev build VerifyFile for missing file to fail")
		}
		if err := v.VerifyPrefix("engine/"); err != nil {
			t.Fatalf("expected dev build VerifyPrefix('engine/') to succeed, got %v", err)
		}
	} else {
		// In !dev builds with placeholder manifest.json ({"files":{}}), verification must reject empty manifest.
		if err == nil || report.OK || report.DevBypass {
			t.Fatalf("expected release build with empty manifest to fail VerifyAll, got report=%+v err=%v", report, err)
		}
		if err := v.VerifyFile(scriptPath); err == nil {
			t.Fatalf("expected release build with empty manifest to reject VerifyFile")
		}
		if err := v.VerifyPrefix("engine/"); err == nil {
			t.Fatalf("expected release build with empty manifest to reject VerifyPrefix")
		}
	}
}

func TestVerifierVerifyPrefix(t *testing.T) {
	root := t.TempDir()
	bridgeBytes := []byte("Write-Output 'bridge'\r\n")
	baseBytes := []byte("function Get-MoleBase {}\r\n")
	histBytes := []byte("Write-Output '{}'\r\n")
	extraBytes := []byte("Write-Output 'extra'\r\n")

	writeTestFile(t, root, "engine/bridge/clean_bridge.ps1", bridgeBytes)
	basePath := writeTestFile(t, root, "engine/lib/core/base.ps1", baseBytes)
	histPath := writeTestFile(t, root, "engine/bin/history.ps1", histBytes)
	writeTestFile(t, root, "engine_extra/other.ps1", extraBytes)

	manifest := Manifest{
		Files: map[string]string{
			"engine/bridge/clean_bridge.ps1": sha256Hex(bridgeBytes),
			"engine/lib/core/base.ps1":       sha256Hex(baseBytes),
			"engine/bin/history.ps1":         sha256Hex(histBytes),
			"engine_extra/other.ps1":         sha256Hex(extraBytes),
			"bin/missing.exe":                sha256Hex([]byte("missing-bin")),
		},
	}

	v := NewVerifier(root, manifest)
	// Prefix "engine/" ignores bin/missing.exe and verifies all engine/ scripts.
	if err := v.VerifyPrefix("engine/"); err != nil {
		t.Fatalf("VerifyPrefix('engine/') failed: %v", err)
	}
	if err := v.VerifyPrefix("bin/"); err == nil {
		t.Fatal("expected VerifyPrefix('bin/') to fail on missing bin/missing.exe")
	}

	// Trailing slash in "engine/" must not match "engine_extra/other.ps1".
	if err := os.Remove(filepath.Join(root, "engine_extra", "other.ps1")); err != nil {
		t.Fatalf("remove engine_extra/other.ps1: %v", err)
	}
	if err := v.VerifyPrefix("engine/"); err != nil {
		t.Fatalf("VerifyPrefix('engine/') unexpectedly checked sibling prefix engine_extra/: %v", err)
	}

	// 1-byte tamper in dot-sourced helper under engine/lib/ must fail VerifyPrefix.
	tamperedBase := append([]byte(nil), baseBytes...)
	tamperedBase[len(tamperedBase)-1] ^= 0x01
	if err := os.WriteFile(basePath, tamperedBase, 0o644); err != nil {
		t.Fatalf("tamper base.ps1: %v", err)
	}
	if err := v.VerifyPrefix("engine/"); err == nil {
		t.Fatal("expected VerifyPrefix('engine/') to fail after 1-byte tamper of base.ps1")
	}

	// Restore base.ps1 and delete engine/bin/history.ps1 -> must fail VerifyPrefix.
	if err := os.WriteFile(basePath, baseBytes, 0o644); err != nil {
		t.Fatalf("restore base.ps1: %v", err)
	}
	if err := os.Remove(histPath); err != nil {
		t.Fatalf("remove history.ps1: %v", err)
	}
	if err := v.VerifyPrefix("engine/"); err == nil {
		t.Fatal("expected VerifyPrefix('engine/') to fail when history.ps1 is missing")
	}

	// Empty manifest and manifest lacking matching prefix must fail closed.
	emptyV := NewVerifier(root, Manifest{})
	if err := emptyV.VerifyPrefix("engine/"); err == nil {
		t.Fatal("expected empty manifest VerifyPrefix('engine/') to fail closed")
	}
	binOnlyV := NewVerifier(root, Manifest{
		Files: map[string]string{"bin/analyze.exe": sha256Hex([]byte("bin"))},
	})
	if err := binOnlyV.VerifyPrefix("engine/"); err == nil {
		t.Fatal("expected manifest without engine/ entries to fail VerifyPrefix('engine/')")
	}

	for _, badPrefix := range []string{"", "   ", "/", "..", "../engine/", `C:\engine\`} {
		if err := v.VerifyPrefix(badPrefix); err == nil {
			t.Errorf("expected invalid prefix %q to fail VerifyPrefix", badPrefix)
		}
	}
}

func TestWhitelistExactAndWildcardCaseInsensitive(t *testing.T) {
	matcher := NewWhitelistMatcher([]string{
		`C:\Users\Admin\Cache\*`,
		`D:\Logs\app-?.log`,
		`E:\Exact\KeepMe.txt`,
	})

	cases := []struct {
		path string
		want bool
	}{
		{`c:\users\admin\cache\foo\bar.tmp`, true},
		{`C:/Users/Admin/Cache/item.dat`, true},
		{`C:\Users\Admin\Cache`, true},
		{`d:\logs\app-1.log`, true},
		{`d:\logs\app-12.log`, false},
		{`e:\exact\keepme.txt`, true},
		{`e:\exact\keepme.txt\child`, true},
		{`e:\exact\other.txt`, false},
		{`C:\Users\Admin\Other\bar.tmp`, false},
	}

	for _, tc := range cases {
		matched, reason := matcher.IsProtected(tc.path)
		if matched != tc.want {
			t.Errorf("IsProtected(%q) = (%v, %q), want %v", tc.path, matched, reason, tc.want)
		}
		if matched && reason == "" {
			t.Errorf("IsProtected(%q) matched without a reason", tc.path)
		}
	}
}

func TestWhitelistBlocksParentOfProtectedChild(t *testing.T) {
	matcher := NewWhitelistMatcher([]string{
		`D:\Work\Secret`,
	})

	blocked := []string{
		`D:\Work\Secret`,
		`D:\Work\Secret\file.txt`,
		`D:\Work`,
		`D:\Work\`,
		`d:\work`,
		`D:\`,
	}
	for _, p := range blocked {
		matched, reason := matcher.IsProtected(p)
		if !matched {
			t.Errorf("IsProtected(%q) = false, want true (reason=%q)", p, reason)
		}
	}

	allowed := []string{
		`D:\Work2`,
		`D:\Work\Public`,
		`D:\Work\Secret2`,
		`C:\Work`,
	}
	for _, p := range allowed {
		matched, reason := matcher.IsProtected(p)
		if matched {
			t.Errorf("IsProtected(%q) = (true, %q), want false", p, reason)
		}
	}
}

func TestWhitelistHandlesVietnamesePaths(t *testing.T) {
	matcher := NewWhitelistMatcher([]string{
		`C:\Users\Nguyễn Văn A\Tài liệu`,
		`D:\Dự án\*`,
	})

	protected := []string{
		`C:\Users\Nguyễn Văn A\Tài liệu`,
		`C:\Users\Nguyễn Văn A\Tài liệu\hợp đồng.docx`,
		`c:\users\nguyễn văn a\tài liệu\HỢP ĐỒNG.DOCX`,
		`C:\Users\Nguyễn Văn A`,
		`C:\Users`,
		`d:\dự án\báo cáo\quý 1.xlsx`,
		`D:\Dự án`,
	}
	for _, p := range protected {
		matched, reason := matcher.IsProtected(p)
		if !matched {
			t.Errorf("IsProtected(%q) = false, want true", p)
		}
		if reason == "" {
			t.Errorf("IsProtected(%q) returned empty reason", p)
		}
	}

	allowed := []string{
		`C:\Users\Nguyễn Văn B\Tài liệu`,
		`C:\Users\Nguyễn Văn A\Downloads`,
		`D:\Dự án cũ`,
	}
	for _, p := range allowed {
		matched, reason := matcher.IsProtected(p)
		if matched {
			t.Errorf("IsProtected(%q) = (true, %q), want false", p, reason)
		}
	}
}

func TestWhitelistMatcherFromFileWithUnicodeBOM(t *testing.T) {
	dir := t.TempDir()
	wlPath := filepath.Join(dir, "whitelist.txt")
	entries := []string{
		`C:\Users\Nguyễn Văn A\Tài liệu\Dự án`,
		`D:\Bảo mật\*.key`,
	}
	if err := config.WriteWhitelist(wlPath, entries); err != nil {
		t.Fatalf("WriteWhitelist failed: %v", err)
	}

	matcher, err := NewWhitelistMatcherFromFile(wlPath)
	if err != nil {
		t.Fatalf("NewWhitelistMatcherFromFile failed: %v", err)
	}

	if matched, _ := matcher.IsProtected(`C:\Users\Nguyễn Văn A\Tài liệu`); !matched {
		t.Fatalf("expected parent of Unicode whitelisted entry to be protected")
	}
	if matched, _ := matcher.IsProtected(`d:\bảo mật\prod.key`); !matched {
		t.Fatalf("expected wildcard Unicode entry to match case-insensitively")
	}
	if matched, _ := matcher.IsProtected(`d:\bảo mật\readme.txt`); matched {
		t.Fatalf("expected non-matching file not to be protected")
	}
}

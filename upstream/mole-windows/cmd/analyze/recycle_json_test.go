package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestWhitelistBOM(t *testing.T, path string, entries []string) {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	buf.WriteString("# Mole whitelist\r\n")
	for _, entry := range entries {
		buf.WriteString(entry)
		buf.WriteString("\r\n")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir whitelist dir: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write whitelist: %v", err)
	}
}

func useEmptyTestWhitelist(t *testing.T) {
	t.Helper()
	t.Setenv("MOLE_WHITELIST_PATH", filepath.Join(t.TempDir(), "missing-whitelist.txt"))
}

func withRecycleOutcomeMock(t *testing.T, outcome recycleOutcome, err error) *[]string {
	t.Helper()
	var calls []string
	previous := recycleItem
	recycleItem = func(path string) (recycleOutcome, error) {
		calls = append(calls, path)
		return outcome, err
	}
	t.Cleanup(func() { recycleItem = previous })
	return &calls
}

func decodeRecycleOutput(t *testing.T, data []byte) recycleJSONResponse {
	t.Helper()
	var resp recycleJSONResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("invalid recycle JSON output: %v\n%s", err, string(data))
	}
	return resp
}

func TestParseArgsRecycleJSONFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	opts, code, keepGoing := parseArgs([]string{"--recycle-json"}, &stdout, &stderr)
	if !keepGoing || code != 0 {
		t.Fatalf("expected parseArgs to succeed, got code=%d keepGoing=%v stderr=%q", code, keepGoing, stderr.String())
	}
	if !opts.recycleJSONMode {
		t.Fatal("expected recycleJSONMode=true")
	}

	opts, _, _ = parseArgs([]string{}, &stdout, &stderr)
	if opts.recycleJSONMode {
		t.Fatal("expected recycleJSONMode=false by default")
	}
}

func TestRecycleJSONRecyclesValidPath(t *testing.T) {
	useEmptyTestWhitelist(t)
	logFile := useTestOperationsLog(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	dir := t.TempDir()
	target := filepath.Join(dir, "stale.log")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{{Path: target, Size: "5 B"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 1 {
		t.Fatalf("expected 1 result, got %d (%+v)", len(resp.Results), resp.Results)
	}
	if resp.Results[0].Path != target || resp.Results[0].Status != "recycled" || resp.Results[0].Error != "" {
		t.Fatalf("unexpected result: %+v", resp.Results[0])
	}
	if len(*calls) != 1 || !strings.EqualFold((*calls)[0], target) {
		t.Fatalf("recycleItem calls = %v, want [%s]", *calls, target)
	}
	logText := readLog(t, logFile)
	if !strings.Contains(logText, "RECYCLED "+target) {
		t.Fatalf("expected operations.log to record RECYCLED, got:\n%s", logText)
	}
}

func TestRecycleJSONRejectsWhitelistedAndAncestor(t *testing.T) {
	_ = useTestOperationsLog(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	secretDir := filepath.Join(workDir, "secret")
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(workDir, "other.tmp")
	if err := os.WriteFile(otherFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	wlPath := filepath.Join(root, "whitelist.txt")
	writeTestWhitelistBOM(t, wlPath, []string{secretDir})
	t.Setenv("MOLE_WHITELIST_PATH", wlPath)

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{
			{Path: secretDir, Size: "0 B"},
			{Path: workDir, Size: "2 B"},
			{Path: strings.ToUpper(secretDir), Size: "0 B"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(resp.Results))
	}
	for i, res := range resp.Results {
		if res.Status != "blocked_whitelist" {
			t.Errorf("result[%d] (%s): got status %q, want blocked_whitelist (err=%q)", i, res.Path, res.Status, res.Error)
		}
		if res.Error == "" {
			t.Errorf("result[%d] (%s): expected non-empty error reason", i, res.Path)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("recycleItem must never be called for whitelisted paths, got %v", *calls)
	}
}

func TestRecycleJSONRejectsWildcardAndUnicodeBOMWhitelist(t *testing.T) {
	_ = useTestOperationsLog(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	root := t.TempDir()
	vnDir := filepath.Join(root, "Tài liệu", "Dự án")
	if err := os.MkdirAll(vnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(root, "secrets", "prod-1.key")
	if err := os.MkdirAll(filepath.Dir(keyFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	safeFile := filepath.Join(root, "secrets", "notes.txt")
	if err := os.WriteFile(safeFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	wlPath := filepath.Join(root, "whitelist.txt")
	writeTestWhitelistBOM(t, wlPath, []string{
		vnDir,
		filepath.Join(root, "secrets", "prod-?.key"),
	})
	t.Setenv("MOLE_WHITELIST_PATH", wlPath)

	parentVN := filepath.Join(root, "Tài liệu")
	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{
			{Path: parentVN, Size: "0 B"},
			{Path: strings.ToLower(keyFile), Size: "6 B"},
			{Path: safeFile, Size: "2 B"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	// Output must be strictly 7-bit ASCII (escaped non-ASCII like \u00e0).
	for i, b := range out.Bytes() {
		if b > 0x7f {
			t.Fatalf("byte %d is non-ASCII (0x%02x) in %s", i, b, out.String())
		}
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(resp.Results))
	}
	if resp.Results[0].Status != "blocked_whitelist" || resp.Results[0].Path != parentVN {
		t.Fatalf("expected Vietnamese parent folder blocked_whitelist, got %+v", resp.Results[0])
	}
	if resp.Results[1].Status != "blocked_whitelist" {
		t.Fatalf("expected wildcard key file blocked_whitelist, got %+v", resp.Results[1])
	}
	if resp.Results[2].Status != "recycled" || resp.Results[2].Path != safeFile {
		t.Fatalf("expected safeFile recycled, got %+v", resp.Results[2])
	}
	if len(*calls) != 1 || !strings.EqualFold((*calls)[0], safeFile) {
		t.Fatalf("recycleItem calls = %v, want [%s]", *calls, safeFile)
	}
}

func TestRecycleJSONRejectsProtectedSystemPath(t *testing.T) {
	_ = useTestOperationsLog(t)
	useEmptyTestWhitelist(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{
			{Path: `C:\Windows`, Size: "1 GB"},
			{Path: `C:\`, Size: "100 GB"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(resp.Results))
	}
	for i, res := range resp.Results {
		if res.Status != "blocked_protected" {
			t.Errorf("result[%d] (%s): got status %q, want blocked_protected", i, res.Path, res.Status)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("recycleItem must never be called for protected paths, got %v", *calls)
	}
}

func TestRecycleJSONReportsPermanentByShellNotFoundAndError(t *testing.T) {
	_ = useTestOperationsLog(t)
	useEmptyTestWhitelist(t)
	dir := t.TempDir()
	permFile := filepath.Join(dir, "huge.iso")
	errFile := filepath.Join(dir, "locked.bin")
	missingFile := filepath.Join(dir, "does-not-exist.tmp")
	for _, f := range []string{permFile, errFile} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	previous := recycleItem
	recycleItem = func(path string) (recycleOutcome, error) {
		if strings.EqualFold(path, permFile) {
			return deletedPermanently, nil
		}
		if strings.EqualFold(path, errFile) {
			return recycledVerified, errors.New("shell failed")
		}
		return recycledVerified, nil
	}
	t.Cleanup(func() { recycleItem = previous })

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{
			{Path: permFile, Size: "10 GB"},
			{Path: missingFile, Size: "0 B"},
			{Path: errFile, Size: "1 B"},
			{Path: `relative\path.txt`, Size: "1 B"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(resp.Results))
	}
	wantStatuses := []string{"permanent_by_shell", "not_found", "error", "error"}
	for i, want := range wantStatuses {
		if resp.Results[i].Status != want {
			t.Errorf("result[%d] (%s): got status %q, want %q (err=%q)", i, resp.Results[i].Path, resp.Results[i].Status, want, resp.Results[i].Error)
		}
	}
}

func TestRecycleJSONProcessesDeepestPathsFirst(t *testing.T) {
	_ = useTestOperationsLog(t)
	useEmptyTestWhitelist(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	root := t.TempDir()
	parentDir := filepath.Join(root, "parent")
	childDir := filepath.Join(parentDir, "child")
	grandchildFile := filepath.Join(childDir, "leaf.txt")
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(grandchildFile, []byte("leaf"), 0o644); err != nil {
		t.Fatal(err)
	}

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{
			{Path: parentDir, Size: "4 B"},
			{Path: grandchildFile, Size: "4 B"},
			{Path: childDir, Size: "4 B"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	// Output preserves caller item order.
	if resp.Results[0].Path != parentDir || resp.Results[1].Path != grandchildFile || resp.Results[2].Path != childDir {
		t.Fatalf("results did not preserve input order: %+v", resp.Results)
	}
	// Execution order must be deepest first.
	if len(*calls) != 3 {
		t.Fatalf("expected 3 recycle calls, got %d (%v)", len(*calls), *calls)
	}
	if !strings.EqualFold((*calls)[0], grandchildFile) || !strings.EqualFold((*calls)[1], childDir) || !strings.EqualFold((*calls)[2], parentDir) {
		t.Fatalf("expected deepest-first execution [%s, %s, %s], got %v", grandchildFile, childDir, parentDir, *calls)
	}
}

func TestRecycleJSONRejectsWhitelistedAncestor(t *testing.T) {
	_ = useTestOperationsLog(t)
	calls := withRecycleOutcomeMock(t, recycledVerified, nil)

	root := t.TempDir()
	home := filepath.Join(root, "profile")
	t.Setenv("USERPROFILE", home)
	t.Setenv("MOLE_WHITELIST_PATH", "")

	workDir := filepath.Join(root, "Work")
	secretDir := filepath.Join(workDir, "Secret")
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wlPath := filepath.Join(home, ".config", "mole", "whitelist.txt")
	writeTestWhitelistBOM(t, wlPath, []string{secretDir})

	reqBody, err := json.Marshal(recycleJSONRequest{
		Items: []recycleJSONItem{{Path: workDir, Size: "0 B"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(reqBody), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if len(resp.Results) != 1 || resp.Results[0].Status != "blocked_whitelist" {
		t.Fatalf("expected blocked_whitelist for parent of whitelisted child, got %+v", resp.Results)
	}
	if len(*calls) != 0 {
		t.Fatalf("recycleItem must never be called, got %v", *calls)
	}
}

func TestRecycleJSONEmptyItemsAndUTF8BOMStdin(t *testing.T) {
	_ = useTestOperationsLog(t)
	useEmptyTestWhitelist(t)
	_ = withRecycleOutcomeMock(t, recycledVerified, nil)

	input := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"items":[]}`)...)
	var out bytes.Buffer
	if err := runRecycleJSONMode(bytes.NewReader(input), &out); err != nil {
		t.Fatalf("runRecycleJSONMode failed: %v", err)
	}

	resp := decodeRecycleOutput(t, out.Bytes())
	if resp.Results == nil || len(resp.Results) != 0 {
		t.Fatalf("expected non-nil empty results slice, got %#v", resp.Results)
	}
}

func TestRecycleJSONInvalidInputReturnsError(t *testing.T) {
	_ = useTestOperationsLog(t)
	useEmptyTestWhitelist(t)
	var out bytes.Buffer
	if err := runRecycleJSONMode(strings.NewReader(`{not-json`), &out); err == nil {
		t.Fatal("expected error for malformed JSON input")
	}
	if out.Len() != 0 {
		t.Fatalf("expected nothing written to stdout on error, got %q", out.String())
	}
}

package mole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"mole-desktop/internal/security"
)

// AnalyzeReport mirrors upstream `mo analyze --json` output with GUI whitelist annotations.
type AnalyzeReport struct {
	ScanStatus string             `json:"scan_status"`
	Path       string             `json:"path"`
	Overview   bool               `json:"overview"`
	Entries    []AnalyzeEntry     `json:"entries"`
	LargeFiles []AnalyzeFileEntry `json:"large_files,omitempty"`
	TotalSize  int64              `json:"total_size"`
	TotalFiles int64              `json:"total_files,omitempty"`
}

// AnalyzeEntry represents one directory or file row in an AnalyzeReport.
type AnalyzeEntry struct {
	ScanStatus      string `json:"scan_status"`
	Name            string `json:"name"`
	Path            string `json:"path"`
	Size            int64  `json:"size"`
	IsDir           bool   `json:"is_dir"`
	Insight         bool   `json:"insight,omitempty"`
	Cleanable       bool   `json:"cleanable,omitempty"`
	LastAccess      string `json:"last_access,omitempty"`
	Whitelisted     bool   `json:"whitelisted"`
	WhitelistReason string `json:"whitelist_reason,omitempty"`
}

// AnalyzeFileEntry represents one large file entry in an AnalyzeReport.
type AnalyzeFileEntry struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	Size            int64  `json:"size"`
	Whitelisted     bool   `json:"whitelisted"`
	WhitelistReason string `json:"whitelist_reason,omitempty"`
}

// RecycleItem describes a target path and display size passed to analyze.exe --recycle-json.
type RecycleItem struct {
	Path string `json:"path"`
	Size string `json:"size"`
}

// RecycleResult describes the outcome of recycling one item via analyze.exe --recycle-json.
type RecycleResult struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// AnalyzeOverview runs `analyze.exe --json` for the Windows drives and profile overview.
func (s *Service) AnalyzeOverview(ctx context.Context) (AnalyzeReport, error) {
	return s.runAnalyzeScan(ctx, "")
}

// AnalyzePath runs `analyze.exe --json <path>` for a specific directory or drive.
func (s *Service) AnalyzePath(ctx context.Context, targetPath string) (AnalyzeReport, error) {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return AnalyzeReport{}, errors.New("analyze path is empty")
	}
	return s.runAnalyzeScan(ctx, targetPath)
}

func (s *Service) runAnalyzeScan(ctx context.Context, targetPath string) (AnalyzeReport, error) {
	analyzeExe := filepath.Join(s.paths.BinDir, "analyze.exe")
	if err := s.verifyFile(analyzeExe); err != nil {
		return AnalyzeReport{}, fmt.Errorf("verify analyze binary: %w", err)
	}

	args := []string{"--json"}
	if targetPath != "" {
		args = append(args, targetPath)
	}

	stdout, stderr, exitCode, err := s.runner(ctx, true, analyzeExe, args, nil, nil, nil)
	if err != nil {
		return AnalyzeReport{}, formatCommandError("analyze.exe", stderr, exitCode, err)
	}

	trimmed := bytes.TrimSpace(bytes.TrimPrefix(stdout, []byte{0xEF, 0xBB, 0xBF}))
	var report AnalyzeReport
	if err := json.Unmarshal(trimmed, &report); err != nil {
		return AnalyzeReport{}, fmt.Errorf("decode analyze JSON: %w", err)
	}

	if err := s.annotateAnalyzeWhitelist(&report); err != nil {
		return AnalyzeReport{}, fmt.Errorf("load whitelist for analyze: %w", err)
	}
	return report, nil
}

func (s *Service) annotateAnalyzeWhitelist(report *AnalyzeReport) error {
	matcher, err := security.NewWhitelistMatcherFromFile(s.paths.WhitelistTxt)
	if err != nil {
		return err
	}
	for i := range report.Entries {
		matched, reason := matcher.IsProtected(report.Entries[i].Path)
		report.Entries[i].Whitelisted = matched
		if matched {
			report.Entries[i].WhitelistReason = reason
		}
	}
	for i := range report.LargeFiles {
		matched, reason := matcher.IsProtected(report.LargeFiles[i].Path)
		report.LargeFiles[i].Whitelisted = matched
		if matched {
			report.LargeFiles[i].WhitelistReason = reason
		}
	}
	return nil
}

// AnalyzeRecycle moves selected paths to the Recycle Bin via `analyze.exe --recycle-json`,
// enforcing upstream protection and Mole's whitelist rules.
func (s *Service) AnalyzeRecycle(ctx context.Context, items []RecycleItem) ([]RecycleResult, error) {
	analyzeExe := filepath.Join(s.paths.BinDir, "analyze.exe")
	if err := s.verifyFile(analyzeExe); err != nil {
		return nil, fmt.Errorf("verify analyze binary: %w", err)
	}
	if len(items) == 0 {
		return []RecycleResult{}, nil
	}

	payload, err := json.Marshal(struct {
		Items []RecycleItem `json:"items"`
	}{Items: items})
	if err != nil {
		return nil, fmt.Errorf("encode recycle request: %w", err)
	}

	var env []string
	if strings.TrimSpace(s.paths.WhitelistTxt) != "" {
		env = append(env, "MOLE_WHITELIST_PATH="+s.paths.WhitelistTxt)
	}

	stdout, stderr, exitCode, runErr := s.runner(ctx, false, analyzeExe, []string{"--recycle-json"}, payload, env, nil)
	if runErr != nil {
		return nil, formatCommandError("analyze.exe --recycle-json", stderr, exitCode, runErr)
	}

	trimmed := bytes.TrimSpace(bytes.TrimPrefix(stdout, []byte{0xEF, 0xBB, 0xBF}))
	var resp struct {
		Results []RecycleResult `json:"results"`
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, fmt.Errorf("decode recycle JSON response: %w", err)
	}
	return resp.Results, nil
}

// RevealInExplorer opens Windows Explorer highlighting targetPath.
func (s *Service) RevealInExplorer(targetPath string) error {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return errors.New("path is empty")
	}
	absPath, err := filepath.Abs(filepath.Clean(targetPath))
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", targetPath, err)
	}
	if _, err := os.Stat(absPath); err != nil {
		return fmt.Errorf("stat %q: %w", absPath, err)
	}
	return s.startExplorer(absPath)
}

func buildExplorerCmdLine(explorerExe, absPath string) string {
	exe := strings.TrimSpace(explorerExe)
	if exe == "" {
		exe = "explorer.exe"
	}
	exePart := exe
	if strings.ContainsAny(exe, " \t") && !strings.HasPrefix(exe, `"`) {
		exePart = `"` + exe + `"`
	}

	cleanPath := strings.ReplaceAll(filepath.Clean(strings.TrimSpace(absPath)), `"`, "")
	if isDriveRoot(cleanPath) {
		return exePart + " " + cleanPath
	}
	// Explorer parses /select, itself and rejects an argument wrapped as "/select,<path>",
	// so quotes are placed solely around the target path in CmdLine.
	return fmt.Sprintf(`%s /select,"%s"`, exePart, cleanPath)
}

func isDriveRoot(p string) bool {
	return len(p) == 3 &&
		((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) &&
		p[1] == ':' &&
		(p[2] == '\\' || p[2] == '/')
}

func defaultRevealInExplorer(absPath string) error {
	explorerExe := "explorer.exe"
	if windir := strings.TrimSpace(os.Getenv("WINDIR")); windir != "" {
		explorerExe = filepath.Join(windir, "explorer.exe")
	}
	cmd := exec.Command(explorerExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: buildExplorerCmdLine(explorerExe, absPath),
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

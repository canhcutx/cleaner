package mole

import (
	"context"
	"fmt"
	"strings"

	"mole-desktop/internal/jobs"
)

// OptimizeOptions selects optimization/diagnostic tasks and dry-run preview mode.
type OptimizeOptions struct {
	Tasks  []string `json:"tasks,omitempty"`
	DryRun bool     `json:"dry_run"`
}

// SystemHealth contains basic hardware/OS metrics collected by optimize_bridge.ps1.
type SystemHealth struct {
	MemoryTotalGB     float64 `json:"memory_total_gb"`
	MemoryUsedGB      float64 `json:"memory_used_gb"`
	MemoryUsedPercent float64 `json:"memory_used_percent"`
	DiskTotalGB       float64 `json:"disk_total_gb"`
	DiskUsedGB        float64 `json:"disk_used_gb"`
	DiskUsedPercent   float64 `json:"disk_used_percent"`
	UptimeDays        float64 `json:"uptime_days"`
	CPUName           string  `json:"cpu_name"`
	CPUCores          int     `json:"cpu_cores"`
}

// StartupProgram describes one registered Windows startup item.
type StartupProgram struct {
	Name     string `json:"name"`
	Command  string `json:"command"`
	Location string `json:"location"`
	Enabled  bool   `json:"enabled"`
}

// OptimizeTaskResult reports the status and detail of one optimization task.
type OptimizeTaskResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// OptimizeResult summarizes an optimize_bridge.ps1 execution.
type OptimizeResult struct {
	DryRun               bool                 `json:"dry_run"`
	Cancelled            bool                 `json:"cancelled"`
	OptimizationsApplied int                  `json:"optimizations_applied"`
	IssuesFound          int                  `json:"issues_found"`
	IssuesFixed          int                  `json:"issues_fixed"`
	Health               *SystemHealth        `json:"health,omitempty"`
	StartupPrograms      []StartupProgram     `json:"startup_programs,omitempty"`
	Tasks                []OptimizeTaskResult `json:"tasks"`
}

var validOptimizeTasks = map[string]struct{}{
	"health":         {},
	"disk_health":    {},
	"disk_optimize":  {},
	"dns":            {},
	"network":        {},
	"startup":        {},
	"windows_update": {},
	"dism":           {},
	"sfc":            {},
}

// Optimize runs selected system maintenance checks/optimizations via optimize_bridge.ps1.
func (s *Service) Optimize(
	ctx context.Context,
	opts OptimizeOptions,
	cancelFile string,
	emit func(jobs.Event),
) (OptimizeResult, error) {
	tasks, err := normalizeOptimizeTasks(opts.Tasks)
	if err != nil {
		return OptimizeResult{}, err
	}

	args := []string{
		"-Tasks", strings.Join(tasks, ","),
		"-EngineDir", s.resolveEngineDir(),
	}
	if opts.DryRun {
		args = append(args, "-DryRun")
	}
	if strings.TrimSpace(cancelFile) != "" {
		args = append(args, "-CancelFile", cancelFile)
	}

	var res OptimizeResult
	useJobObject := opts.DryRun
	if err := s.runPowerShellBridge(ctx, useJobObject, false, "optimize_bridge.ps1", args, emit, &res); err != nil {
		return OptimizeResult{}, err
	}
	if res.Cancelled {
		return res, jobs.ErrCooperativeCancel
	}
	return res, nil
}

func normalizeOptimizeTasks(raw []string) ([]string, error) {
	if len(raw) == 0 {
		// SFC and DISM are intentionally excluded by default per Global Constraints.
		return []string{"health", "disk_health", "disk_optimize", "dns", "network", "startup", "windows_update"}, nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		t := strings.ToLower(strings.TrimSpace(item))
		if t == "" {
			continue
		}
		if _, ok := validOptimizeTasks[t]; !ok {
			return nil, fmt.Errorf("unsupported optimize task %q", item)
		}
		if _, ok := seen[t]; !ok {
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no optimize tasks selected")
	}
	return out, nil
}

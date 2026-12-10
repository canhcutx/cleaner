package mole

import (
	"context"

	"mole-desktop/internal/jobs"
)

// InstalledApp represents one application discovered by Mole's Registry and Store scanners.
type InstalledApp struct {
	Key             string `json:"key"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	Source          string `json:"source"`
	Version         string `json:"version,omitempty"`
	Publisher       string `json:"publisher,omitempty"`
	Path            string `json:"path,omitempty"`
	Size            string `json:"size"`
	SizeBytes       *int64 `json:"size_bytes,omitempty"`
	UninstallMethod string `json:"uninstall_method"`
}

// UninstallAppResult summarizes the outcome for one uninstalled application.
type UninstallAppResult struct {
	Key                   string `json:"key"`
	Name                  string `json:"name"`
	Source                string `json:"source,omitempty"`
	Status                string `json:"status"`
	AppUninstalled        bool   `json:"app_uninstalled"`
	LeftoverPath          string `json:"leftover_path,omitempty"`
	LeftoverStatus        string `json:"leftover_status,omitempty"`
	LeftoverAdminRequired bool   `json:"leftover_admin_required,omitempty"`
	Detail                string `json:"detail,omitempty"`
}

// UninstallResult summarizes a sequential batch uninstall operation.
type UninstallResult struct {
	Cancelled      bool                 `json:"cancelled"`
	SuccessCount   int                  `json:"success_count"`
	PartialCount   int                  `json:"partial_count"`
	RemainingCount int                  `json:"remaining_count"`
	FailCount      int                  `json:"fail_count"`
	Apps           []UninstallAppResult `json:"apps"`
}

// ListApps returns installed applications via uninstall_bridge.ps1 -Action list.
func (s *Service) ListApps(ctx context.Context, rescan bool) ([]InstalledApp, error) {
	args := []string{"-Action", "list", "-EngineDir", s.resolveEngineDir()}
	if rescan {
		args = append(args, "-Rescan")
	}

	var resp struct {
		Apps  []InstalledApp `json:"apps"`
		Count int            `json:"count"`
	}
	if err := s.runPowerShellBridge(ctx, true, false, "uninstall_bridge.ps1", args, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Apps == nil {
		return []InstalledApp{}, nil
	}
	return resp.Apps, nil
}

// UninstallOptions configures sequential uninstall execution or dry-run preview.
type UninstallOptions struct {
	Keys   []string `json:"keys"`
	DryRun bool     `json:"dry_run"`
}

// UninstallApps runs sequential uninstallers for the selected app keys via uninstall_bridge.ps1.
func (s *Service) UninstallApps(
	ctx context.Context,
	keys []string,
	cancelFile string,
	emit func(jobs.Event),
) (UninstallResult, error) {
	return s.UninstallAppsWithOptions(ctx, UninstallOptions{Keys: keys}, cancelFile, emit)
}

// UninstallAppsWithOptions runs sequential uninstallers or a dry-run preview via uninstall_bridge.ps1.
func (s *Service) UninstallAppsWithOptions(
	ctx context.Context,
	opts UninstallOptions,
	cancelFile string,
	emit func(jobs.Event),
) (UninstallResult, error) {
	var extraArgs []string
	if opts.DryRun {
		extraArgs = append(extraArgs, "-DryRun")
	}
	var res UninstallResult
	ran, err := s.runBridgeWithItemsFile(
		ctx,
		opts.DryRun,
		"uninstall_bridge.ps1",
		"uninstall",
		"-KeysFile",
		"mole-uninstall",
		opts.Keys,
		extraArgs,
		cancelFile,
		emit,
		&res,
	)
	if err != nil {
		return UninstallResult{}, err
	}
	if !ran {
		return UninstallResult{Apps: []UninstallAppResult{}}, nil
	}
	if res.Cancelled {
		return res, jobs.ErrCooperativeCancel
	}
	return res, nil
}

package mole

import (
	"context"
	"fmt"
	"strings"

	"mole-desktop/internal/jobs"
)

// CleanOptions configures which cleanup categories run and whether deletion is simulated.
type CleanOptions struct {
	Categories []string `json:"categories,omitempty"`
	DryRun     bool     `json:"dry_run"`
	System     bool     `json:"system"`
	GameMedia  bool     `json:"game_media"`
	GpuShaders bool     `json:"gpu_shaders"`
}

// CleanPreviewItem represents one path recorded in clean-list.txt during a dry-run.
type CleanPreviewItem struct {
	Description string `json:"description"`
	Path        string `json:"path"`
}

// CleanCategoryResult summarizes cleanup results for one Mole clean category.
type CleanCategoryResult struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Status         string             `json:"status"`
	Items          int                `json:"items"`
	Bytes          int64              `json:"bytes"`
	SizeHuman      string             `json:"size_human"`
	OwnerCleanups  int                `json:"owner_cleanups,omitempty"`
	Paths          []CleanPreviewItem `json:"paths,omitempty"`
	PathsTruncated bool               `json:"paths_truncated,omitempty"`
	Error          string             `json:"error,omitempty"`
}

// CleanResult summarizes a completed or cancelled clean operation.
type CleanResult struct {
	DryRun        bool                  `json:"dry_run"`
	Cancelled     bool                  `json:"cancelled"`
	TotalItems    int                   `json:"total_items"`
	TotalBytes    int64                 `json:"total_bytes"`
	TotalHuman    string                `json:"total_human"`
	FreeSpace     string                `json:"free_space"`
	CleanListFile string                `json:"clean_list_file,omitempty"`
	Categories    []CleanCategoryResult `json:"categories"`
}

var validCleanCategories = map[string]struct{}{
	"user":        {},
	"browsers":    {},
	"apps_cache":  {},
	"dev":         {},
	"apps":        {},
	"game_media":  {},
	"gpu_shaders": {},
	"system":      {},
}

// Clean executes Mole cleanup categories via clean_bridge.ps1.
func (s *Service) Clean(
	ctx context.Context,
	opts CleanOptions,
	cancelFile string,
	emit func(jobs.Event),
) (CleanResult, error) {
	categories, err := buildCleanCategories(opts)
	if err != nil {
		return CleanResult{}, err
	}

	args := []string{
		"-Categories", strings.Join(categories, ","),
		"-EngineDir", s.resolveEngineDir(),
	}
	if opts.DryRun {
		args = append(args, "-DryRun")
	}
	if strings.TrimSpace(cancelFile) != "" {
		args = append(args, "-CancelFile", cancelFile)
	}

	var res CleanResult
	useJobObject := opts.DryRun
	if err := s.runPowerShellBridge(ctx, useJobObject, false, "clean_bridge.ps1", args, emit, &res); err != nil {
		return CleanResult{}, err
	}
	if res.Cancelled {
		return res, jobs.ErrCooperativeCancel
	}
	return res, nil
}

func buildCleanCategories(opts CleanOptions) ([]string, error) {
	out := make([]string, 0, 8)
	seen := make(map[string]struct{}, 8)
	appendUnique := func(cat string) {
		if _, ok := seen[cat]; ok {
			return
		}
		seen[cat] = struct{}{}
		out = append(out, cat)
	}

	if len(opts.Categories) == 0 {
		for _, base := range []string{"user", "browsers", "apps_cache", "dev", "apps"} {
			appendUnique(base)
		}
	} else {
		for _, raw := range opts.Categories {
			cat := strings.ToLower(strings.TrimSpace(raw))
			if cat == "" {
				continue
			}
			if _, ok := validCleanCategories[cat]; !ok {
				return nil, fmt.Errorf("unsupported clean category %q", raw)
			}
			appendUnique(cat)
		}
	}

	if opts.GpuShaders {
		appendUnique("gpu_shaders")
	}
	if opts.GameMedia {
		appendUnique("game_media")
	}
	if opts.System {
		appendUnique("system")
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no clean categories selected")
	}
	return out, nil
}

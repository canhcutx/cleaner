package mole

import (
	"context"

	"mole-desktop/internal/jobs"
)

// PurgeArtifact describes one cleanable project build artifact discovered by Mole Purge.
type PurgeArtifact struct {
	Path        string `json:"path"`
	Project     string `json:"project"`
	ProjectPath string `json:"project_path"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Language    string `json:"language"`
	SizeBytes   int64  `json:"size_bytes"`
	SizeHuman   string `json:"size_human"`
	AgeDays     int    `json:"age_days"`
	HeldBy      string `json:"held_by"`
}

// PurgeProject groups cleanable artifacts under a single detected project directory.
type PurgeProject struct {
	Path           string          `json:"path"`
	Name           string          `json:"name"`
	DisplayPath    string          `json:"display_path"`
	Marker         string          `json:"marker"`
	TotalSizeBytes int64           `json:"total_size_bytes"`
	TotalSizeHuman string          `json:"total_size_human"`
	Artifacts      []PurgeArtifact `json:"artifacts"`
}

// PurgeScanResult contains configured search roots, projects, and artifacts from purge_bridge.ps1 -Action scan.
type PurgeScanResult struct {
	Cancelled       bool            `json:"cancelled"`
	SearchPaths     []string        `json:"search_paths"`
	ConfiguredPaths []string        `json:"configured_paths,omitempty"`
	HeldCount       int             `json:"held_count"`
	TotalSizeBytes  int64           `json:"total_size_bytes"`
	TotalSizeHuman  string          `json:"total_size_human"`
	Projects        []PurgeProject  `json:"projects"`
	Artifacts       []PurgeArtifact `json:"artifacts"`
}

// PurgeItemResult reports the removal status for one artifact path.
type PurgeItemResult struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Bytes  int64  `json:"bytes"`
	Detail string `json:"detail,omitempty"`
}

// PurgeRemoveResult summarizes a batch artifact removal via purge_bridge.ps1 -Action remove.
type PurgeRemoveResult struct {
	Cancelled    bool              `json:"cancelled"`
	RemovedCount int               `json:"removed_count"`
	HeldCount    int               `json:"held_count"`
	FailedCount  int               `json:"failed_count"`
	BytesFreed   int64             `json:"bytes_freed"`
	TotalHuman   string            `json:"total_human"`
	Results      []PurgeItemResult `json:"results"`
}

// PurgeScan discovers cleanable developer project artifacts via purge_bridge.ps1.
func (s *Service) PurgeScan(ctx context.Context) (PurgeScanResult, error) {
	args := []string{"-Action", "scan", "-EngineDir", s.resolveEngineDir()}
	var res PurgeScanResult
	if err := s.runPowerShellBridge(ctx, true, false, "purge_bridge.ps1", args, nil, &res); err != nil {
		return PurgeScanResult{}, err
	}
	if res.SearchPaths == nil {
		res.SearchPaths = []string{}
	}
	if res.Projects == nil {
		res.Projects = []PurgeProject{}
	}
	if res.Artifacts == nil {
		res.Artifacts = []PurgeArtifact{}
	}
	return res, nil
}

// PurgeRemove permanently deletes the user-selected artifact paths via purge_bridge.ps1.
func (s *Service) PurgeRemove(
	ctx context.Context,
	paths []string,
	cancelFile string,
	emit func(jobs.Event),
) (PurgeRemoveResult, error) {
	var res PurgeRemoveResult
	ran, err := s.runMutatingBridgeWithItemsFile(
		ctx,
		"purge_bridge.ps1",
		"remove",
		"-PathsFile",
		"mole-purge",
		paths,
		cancelFile,
		emit,
		&res,
	)
	if err != nil {
		return PurgeRemoveResult{}, err
	}
	if !ran {
		return PurgeRemoveResult{Results: []PurgeItemResult{}}, nil
	}
	if res.Cancelled {
		return res, jobs.ErrCooperativeCancel
	}
	return res, nil
}

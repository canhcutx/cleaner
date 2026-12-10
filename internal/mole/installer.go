package mole

import (
	"context"

	"mole-desktop/internal/jobs"
)

// InstallerItem describes a verified >= 14-day-old .msi file in the user's Downloads folder.
type InstallerItem struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	SizeBytes  int64  `json:"size_bytes"`
	SizeHuman  string `json:"size_human"`
	AgeDays    int    `json:"age_days"`
	ArrivalUTC string `json:"arrival_utc,omitempty"`
}

// InstallerScanResult contains the discovered old installers from installer_bridge.ps1 -Action scan.
type InstallerScanResult struct {
	DownloadsDir string          `json:"downloads_dir"`
	HeldCount    int             `json:"held_count"`
	Count        int             `json:"count"`
	TotalBytes   int64           `json:"total_bytes"`
	TotalHuman   string          `json:"total_human"`
	Items        []InstallerItem `json:"items"`
}

// InstallerItemResult reports the Recycle Bin outcome for one installer file.
type InstallerItemResult struct {
	Path   string `json:"path"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status"`
	Bytes  int64  `json:"bytes"`
	Detail string `json:"detail,omitempty"`
}

// InstallerRemoveResult summarizes moving selected installers to the Recycle Bin.
type InstallerRemoveResult struct {
	Cancelled     bool                  `json:"cancelled"`
	RecycledCount int                   `json:"recycled_count"`
	BytesRecycled int64                 `json:"bytes_recycled"`
	TotalHuman    string                `json:"total_human"`
	HeldCount     int                   `json:"held_count"`
	KeptCount     int                   `json:"kept_count"`
	Results       []InstallerItemResult `json:"results"`
}

// InstallerScan scans Downloads for verified .msi installers >= 14 days old.
func (s *Service) InstallerScan(ctx context.Context) (InstallerScanResult, error) {
	args := []string{"-Action", "scan", "-EngineDir", s.resolveEngineDir()}
	var res InstallerScanResult
	if err := s.runPowerShellBridge(ctx, true, false, "installer_bridge.ps1", args, nil, &res); err != nil {
		return InstallerScanResult{}, err
	}
	if res.Items == nil {
		res.Items = []InstallerItem{}
	}
	return res, nil
}

// InstallerRemove moves selected verified .msi files to the Recycle Bin via installer_bridge.ps1.
func (s *Service) InstallerRemove(
	ctx context.Context,
	paths []string,
	cancelFile string,
	emit func(jobs.Event),
) (InstallerRemoveResult, error) {
	var res InstallerRemoveResult
	ran, err := s.runMutatingBridgeWithItemsFile(
		ctx,
		"installer_bridge.ps1",
		"remove",
		"-PathsFile",
		"mole-installer",
		paths,
		cancelFile,
		emit,
		&res,
	)
	if err != nil {
		return InstallerRemoveResult{}, err
	}
	if !ran {
		return InstallerRemoveResult{Results: []InstallerItemResult{}}, nil
	}
	if res.Cancelled {
		return res, jobs.ErrCooperativeCancel
	}
	return res, nil
}

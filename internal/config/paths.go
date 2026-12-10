package config

import (
	"os"
	"path/filepath"
)

// Paths holds resolved Mole CLI shared config paths and Mole Desktop runtime directories.
type Paths struct {
	ConfigDir       string
	DesktopJSON     string
	WhitelistTxt    string
	PurgePathsTxt   string
	OperationsLog   string
	CleanListTxt    string
	TelemetryJSONL  string
	AppRoot         string
	BinDir          string
	EngineDir       string
	BridgeDir       string
	InstalledMarker string
}

// ResolvePaths resolves user Mole config files and application asset paths from appRoot.
// When appRoot is empty, it falls back to the directory of the current executable.
func ResolvePaths(appRoot string) Paths {
	homeDir, err := os.UserHomeDir()
	if err != nil || homeDir == "" {
		homeDir = os.Getenv("USERPROFILE")
	}

	if appRoot == "" {
		if exePath, exeErr := os.Executable(); exeErr == nil {
			appRoot = filepath.Dir(exePath)
		} else {
			appRoot = "."
		}
	}
	appRoot = filepath.Clean(appRoot)

	configDir := filepath.Join(homeDir, ".config", "mole")
	engineDir := filepath.Join(appRoot, "engine")
	bridgeDir := filepath.Join(engineDir, "bridge")
	// In local dev runs from the repo root, bridge/ lives alongside upstream/mole-windows/ rather than engine/bridge/.
	if _, statErr := os.Stat(bridgeDir); os.IsNotExist(statErr) {
		devBridgeDir := filepath.Join(appRoot, "bridge")
		if info, devErr := os.Stat(devBridgeDir); devErr == nil && info.IsDir() {
			bridgeDir = devBridgeDir
		}
	}

	return Paths{
		ConfigDir:       configDir,
		DesktopJSON:     filepath.Join(configDir, "desktop.json"),
		WhitelistTxt:    filepath.Join(configDir, "whitelist.txt"),
		PurgePathsTxt:   filepath.Join(configDir, "purge_paths.txt"),
		OperationsLog:   filepath.Join(configDir, "operations.log"),
		CleanListTxt:    filepath.Join(configDir, "clean-list.txt"),
		TelemetryJSONL:  filepath.Join(configDir, "telemetry.jsonl"),
		AppRoot:         appRoot,
		BinDir:          filepath.Join(appRoot, "bin"),
		EngineDir:       engineDir,
		BridgeDir:       bridgeDir,
		InstalledMarker: filepath.Join(appRoot, ".installed"),
	}
}

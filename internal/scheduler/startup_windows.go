//go:build windows

package scheduler

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runRegistryKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupValueName   = "MoleDesktop"
)

type startupKey interface {
	GetStringValue(name string) (val string, valtype uint32, err error)
	SetStringValue(name, value string) error
	DeleteValue(name string) error
	Close() error
}

type startupStore interface {
	OpenKey(path string, access uint32) (startupKey, error)
	CreateKey(path string, access uint32) (startupKey, bool, error)
}

type windowsRegistryStore struct {
	root registry.Key
}

func (s windowsRegistryStore) OpenKey(path string, access uint32) (startupKey, error) {
	return registry.OpenKey(s.root, path, access)
}

func (s windowsRegistryStore) CreateKey(path string, access uint32) (startupKey, bool, error) {
	return registry.CreateKey(s.root, path, access)
}

var defaultStartupStore startupStore = windowsRegistryStore{root: registry.CURRENT_USER}

// SetStartWithWindows adds or removes the HKCU Run entry for MoleDesktop ("<exe>" --minimized).
func SetStartWithWindows(enabled bool, exePath string) error {
	return setStartWithWindows(defaultStartupStore, runRegistryKeyPath, startupValueName, enabled, exePath)
}

// GetStartWithWindows reports whether the HKCU Run entry for MoleDesktop is present.
func GetStartWithWindows() (bool, error) {
	return getStartWithWindows(defaultStartupStore, runRegistryKeyPath, startupValueName)
}

func setStartWithWindows(store startupStore, keyPath, valueName string, enabled bool, exePath string) error {
	if !enabled {
		key, err := store.OpenKey(keyPath, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("open startup registry key: %w", err)
		}
		defer key.Close()

		if err := key.DeleteValue(valueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("delete startup registry value: %w", err)
		}
		return nil
	}

	exe := strings.TrimSpace(exePath)
	if exe == "" {
		resolved, err := os.Executable()
		if err != nil || strings.TrimSpace(resolved) == "" {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		exe = resolved
	}
	exe = filepath.Clean(exe)
	command := fmt.Sprintf(`"%s" --minimized`, exe)

	key, _, err := store.CreateKey(keyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create startup registry key: %w", err)
	}
	defer key.Close()

	if err := key.SetStringValue(valueName, command); err != nil {
		return fmt.Errorf("write startup registry value: %w", err)
	}
	return nil
}

func getStartWithWindows(store startupStore, keyPath, valueName string) (bool, error) {
	key, err := store.OpenKey(keyPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("open startup registry key: %w", err)
	}
	defer key.Close()

	val, _, err := key.GetStringValue(valueName)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read startup registry value: %w", err)
	}
	return strings.TrimSpace(val) != "", nil
}

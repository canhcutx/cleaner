package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const createNoWindow uint32 = 0x08000000

var defaultAllowedHosts = map[string]struct{}{
	"github.com":                        {},
	"objects.githubusercontent.com":     {},
	"release-assets.githubusercontent.com": {},
}

func validateUpdateURL(rawURL string, allowedHosts map[string]struct{}) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("empty update URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid update URL: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%w: %q", ErrInsecureScheme, parsed.Scheme)
	}
	host := strings.ToLower(parsed.Hostname())
	if _, ok := allowedHosts[host]; !ok {
		return fmt.Errorf("%w: %q", ErrUntrustedHost, host)
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: unexpected port %q", ErrUntrustedHost, port)
	}
	return nil
}

// DownloadAndVerify downloads checksums.txt and MoleDesktop-Setup.exe into
// %LOCALAPPDATA%\Temp\MoleDesktop-Update\, enforcing HTTPS and the exact host allowlist
// on both initial URLs and every 302 redirect hop, and verifies streaming SHA-256.
// In portable mode (!IsInstalledMode()), it immediately returns ErrPortableMode.
func (u *Updater) DownloadAndVerify(ctx context.Context, info UpdateCheckResult, onProgress func(int64, int64)) (string, error) {
	if !u.IsInstalledMode() {
		return "", ErrPortableMode
	}
	if strings.TrimSpace(info.InstallerURL) == "" {
		return "", errors.New("missing installer download URL")
	}
	if strings.TrimSpace(info.ChecksumsURL) == "" {
		return "", errors.New("missing checksums.txt download URL")
	}

	if err := validateUpdateURL(info.ChecksumsURL, u.allowedHosts); err != nil {
		return "", err
	}
	if err := validateUpdateURL(info.InstallerURL, u.allowedHosts); err != nil {
		return "", err
	}

	if ctx == nil {
		ctx = context.Background()
	}

	client := u.newDownloadClient()

	expectedHash, err := u.fetchExpectedChecksum(ctx, client, info.ChecksumsURL)
	if err != nil {
		return "", err
	}

	updateDir := updateTempDir()
	if err := os.MkdirAll(updateDir, 0o755); err != nil {
		return "", fmt.Errorf("create update temp dir: %w", err)
	}
	destPath := filepath.Join(updateDir, installerAssetName)
	_ = os.Remove(destPath)

	if err := u.downloadAndHash(ctx, client, info.InstallerURL, destPath, expectedHash, onProgress); err != nil {
		_ = os.Remove(destPath)
		return "", err
	}
	return destPath, nil
}

// LaunchSilentUpdate starts the verified installer silently with /SILENT /CLOSEAPPLICATIONS /RESTARTAPPLICATIONS.
func (u *Updater) LaunchSilentUpdate(installerPath string) error {
	if !u.IsInstalledMode() {
		return ErrPortableMode
	}
	cleanPath := strings.TrimSpace(installerPath)
	if cleanPath == "" {
		return errors.New("installer path is empty")
	}
	info, err := os.Stat(cleanPath)
	if err != nil {
		return fmt.Errorf("stat installer: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("installer path %q is a directory", cleanPath)
	}

	args := []string{"/SILENT", "/CLOSEAPPLICATIONS", "/RESTARTAPPLICATIONS"}
	return u.launchFn(cleanPath, args, createNoWindow)
}

func defaultLaunchDetached(exe string, args []string, creationFlags uint32) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: creationFlags,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func (u *Updater) newDownloadClient() *http.Client {
	var transport http.RoundTripper
	if u.httpClient != nil && u.httpClient.Transport != nil {
		transport = u.httpClient.Transport
	}
	return &http.Client{
		Transport: transport,
		Timeout:   15 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if err := validateUpdateURL(req.URL.String(), u.allowedHosts); err != nil {
				return err
			}
			req.Header.Set("User-Agent", fmt.Sprintf("MoleDesktop/%s", u.userAgentVersion()))
			return nil
		},
	}
}

func (u *Updater) fetchExpectedChecksum(ctx context.Context, client *http.Client, checksumsURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("MoleDesktop/%s", u.userAgentVersion()))

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("download checksums.txt returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read checksums.txt: %w", err)
	}
	return parseChecksumForAsset(string(body), installerAssetName)
}

func (u *Updater) downloadAndHash(
	ctx context.Context,
	client *http.Client,
	installerURL string,
	destPath string,
	expectedHex string,
	onProgress func(int64, int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, installerURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("MoleDesktop/%s", u.userAgentVersion()))

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("download installer returned HTTP %d", resp.StatusCode)
	}

	outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("create temp installer: %w", err)
	}

	hasher := sha256.New()
	mw := io.MultiWriter(outFile, hasher)

	buf := make([]byte, 32*1024)
	var downloaded int64
	total := resp.ContentLength

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := mw.Write(buf[:n]); writeErr != nil {
				_ = outFile.Close()
				return fmt.Errorf("write installer: %w", writeErr)
			}
			downloaded += int64(n)
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = outFile.Close()
			return fmt.Errorf("stream installer: %w", readErr)
		}
	}

	if err := outFile.Sync(); err != nil {
		_ = outFile.Close()
		return fmt.Errorf("sync installer: %w", err)
	}
	if err := outFile.Close(); err != nil {
		return fmt.Errorf("close installer: %w", err)
	}

	actualHex := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	if subtle.ConstantTimeCompare([]byte(actualHex), []byte(strings.ToLower(expectedHex))) != 1 {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedHex, actualHex)
	}
	return nil
}

func parseChecksumForAsset(checksumsText, assetName string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(checksumsText))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isValidSHA256Hex(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		name = filepath.Base(strings.ReplaceAll(name, `\`, `/`))
		if name == assetName {
			return sum, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrChecksumNotFound, assetName)
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func updateTempDir() string {
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		return filepath.Join(localAppData, "Temp", "MoleDesktop-Update")
	}
	return filepath.Join(os.TempDir(), "MoleDesktop-Update")
}

package sources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// DownloadFile streams a remote bulk regulatory dataset to destPath via a temporary file
// so interrupted downloads never leave corrupt archives behind.
func DownloadFile(ctx context.Context, rawURL, destPath string, httpClient *http.Client) (int64, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Minute}
	}
	cleanDest := filepath.Clean(destPath)
	if err := os.MkdirAll(filepath.Dir(cleanDest), 0o750); err != nil {
		return 0, fmt.Errorf("create download directory: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", "RxGuard-ETL/1.2")

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("download %s: %w", rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("download %s returned HTTP %d", rawURL, resp.StatusCode)
	}

	out, err := os.CreateTemp(filepath.Dir(cleanDest), ".rxguard-dl-*.part")
	if err != nil {
		return 0, fmt.Errorf("create temp file in %s: %w", filepath.Dir(cleanDest), err)
	}
	tmpPath := out.Name()

	n, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("stream download body: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("close downloaded file: %w", closeErr)
	}
	if err := os.Rename(tmpPath, cleanDest); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("finalize download %s: %w", cleanDest, err)
	}
	return n, nil
}

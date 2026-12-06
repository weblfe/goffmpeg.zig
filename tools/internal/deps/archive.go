package deps

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// newHTTPClient 创建带代理与超时的 HTTP 客户端。
// newHTTPClient builds an HTTP client with proxy and timeout configured.
func newHTTPClient(proxy string, timeout time.Duration) (*http.Client, error) {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, fmt.Errorf("parse proxy %q: %w", proxy, err)
		}
		transport.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: transport, Timeout: timeout}, nil
}

// downloadFile 下载 rawURL 到 dest，先写临时文件再重命名。
// downloadFile downloads rawURL to dest via a temporary file and rename.
func downloadFile(
	ctx context.Context,
	client *http.Client,
	rawURL, dest string,
	force bool,
	logger *log.Logger,
	displayPath string,
) error {
	if !force {
		if fi, err := os.Stat(dest); err == nil && !fi.IsDir() && fi.Size() > 0 {
			logger.Printf("skip download (exists): %s", displayPath)
			return nil
		}
	}

	logger.Printf("download %s -> %s", rawURL, displayPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ffdeps/1.0 (+https://github.com/allyourcodebase/ffmpeg)")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: unexpected status %s", rawURL, resp.Status)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", dest, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(dest)
		if err := os.Rename(tmpName, dest); err != nil {
			return fmt.Errorf("rename to %s: %w", dest, err)
		}
	}
	return nil
}

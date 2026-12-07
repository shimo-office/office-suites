package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	updateNoticeNPMURL     = "https://registry.npmjs.org/shimo-net-cli/latest"
	updateNoticeTimeout    = 2500 * time.Millisecond
	updateNoticeCacheTTL   = 6 * time.Hour
	updateNoticeFailureTTL = 15 * time.Minute
)

type updateNoticeCache struct {
	Version   string    `json:"version,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// The ordinary command and the bounded version lookup can run concurrently.
// The notice is written separately from all command output.
func runCLI(app *App, stderr io.Writer, check func() string) error {
	if os.Getenv("SHIMO_NET_NO_UPDATE_CHECK") == "1" || app.Cmd == "update" || app.validateOptions() != nil || dispatch(app)[app.Cmd] == nil {
		return app.Run()
	}
	result := make(chan string, 1)
	go func() { result <- check() }()
	err := app.Run()
	latest := <-result
	// In JSON mode failures already reserve stderr for the error object.
	if latest != "" && (err == nil || !app.JSON) {
		fmt.Fprintf(stderr, "shimo-net 有新版本：%s → %s。运行 shimo-net update 安装。\n", version, latest)
	}
	return err
}

func checkUpdateNotice() string {
	u := updateRuntime{current: version, goos: runtime.GOOS, goarch: runtime.GOARCH, executable: os.Executable,
		client: &http.Client{Timeout: updateNoticeTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	return u.latestNoticeVersion(stateDir(), time.Now())
}

func (u updateRuntime) latestNoticeVersion(dir string, now time.Time) string {
	path, err := u.executable()
	if err != nil {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	source := "github"
	if isNPMUpdateBinary(path) {
		source = "npm"
	}
	cacheName := "update-check-" + source + ".json"
	root, err := openUpdateNoticeDir(dir)
	var cache updateNoticeCache
	if err == nil {
		defer root.Close()
		cache = readUpdateNoticeCache(root, cacheName)
	}
	ttl := updateNoticeCacheTTL
	if cache.Version == "" {
		ttl = updateNoticeFailureTTL
	}
	age := now.Sub(cache.CheckedAt)
	if age < 0 || age >= ttl {
		ctx, cancel := context.WithTimeout(context.Background(), updateNoticeTimeout)
		defer cancel()
		cache = updateNoticeCache{Version: u.fetchNoticeVersion(ctx, source), CheckedAt: now}
		if root != nil {
			saveUpdateNoticeCache(root, cacheName, cache)
		}
	}
	if comparison, err := compareUpdateVersions(cache.Version, u.current); err == nil && comparison > 0 {
		return cache.Version
	}
	return ""
}

func (u updateRuntime) fetchNoticeVersion(ctx context.Context, source string) string {
	if source == "npm" {
		body, err := u.get(ctx, updateNoticeNPMURL, 2<<20)
		if err != nil {
			return ""
		}
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(body, &pkg) != nil {
			return ""
		}
		if _, err := compareUpdateVersions(pkg.Version, u.current); err != nil {
			return ""
		}
		return pkg.Version
	}
	release, latest, err := u.latestRelease(ctx)
	if err != nil {
		return ""
	}
	if comparison, err := compareUpdateVersions(latest, u.current); err == nil && comparison > 0 {
		assetName, err := updateAssetName(u.goos, u.goarch)
		if err != nil {
			return ""
		}
		if _, err = release.asset(assetName); err != nil {
			return ""
		}
	}
	return latest
}

func openUpdateNoticeDir(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if !os.IsNotExist(err) {
		return root, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	parent, err := os.OpenRoot(volume)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	relative := strings.TrimPrefix(abs, volume)
	if err := parent.MkdirAll(relative, 0o700); err != nil {
		return nil, err
	}
	return parent.OpenRoot(relative)
}

func readUpdateNoticeCache(root *os.Root, name string) updateNoticeCache {
	var cache updateNoticeCache
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return cache
	}
	file, err := root.Open(name)
	if err != nil {
		return cache
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 4096)).Decode(&cache) != nil {
		return updateNoticeCache{}
	}
	if cache.Version != "" {
		if _, err := compareUpdateVersions(cache.Version, cache.Version); err != nil {
			return updateNoticeCache{}
		}
	}
	return cache
}

func saveUpdateNoticeCache(root *os.Root, name string, cache updateNoticeCache) {
	temp := ".update-check-" + rand.Text()
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return
	}
	defer root.Remove(temp)
	writeErr := json.NewEncoder(file).Encode(cache)
	closeErr := file.Close()
	if writeErr == nil && closeErr == nil {
		_ = root.Rename(temp, name)
	}
}

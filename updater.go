package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	githubRepoSlug = "lierth/taskpod"
	fallbackAppVer = "1.1.0"
)

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// currentAppVersion resolves the running version from MyGo bundle metadata or fallback.
func currentAppVersion(override string) string {
	v := strings.TrimSpace(override)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return fallbackAppVer
	}
	return v
}

// currentAppBundlePath returns the enclosing .app bundle path when running as a packaged macOS app.
func currentAppBundlePath() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// Expected layout: /Applications/TaskPod.app/Contents/MacOS/TaskPod
	dir := exe
	for i := 0; i < 4; i++ {
		dir = filepath.Dir(dir)
		if strings.HasSuffix(dir, ".app") {
			return dir, true
		}
	}
	return "", false
}

func canWriteBundleParent(bundlePath string) bool {
	if bundlePath == "" {
		return false
	}
	probe, err := os.MkdirTemp(filepath.Dir(bundlePath), ".taskpod-update-probe-")
	if err != nil {
		return false
	}
	_ = os.RemoveAll(probe)
	return true
}

// compareSemver compares two semantic version strings (with optional leading 'v' and prerelease).
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
func compareSemver(a, b string) int {
	pa, preA := splitSemver(a)
	pb, preB := splitSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	if preA == "" && preB == "" {
		return 0
	}
	if preA == "" {
		return 1
	}
	if preB == "" {
		return -1
	}
	if preA < preB {
		return -1
	}
	if preA > preB {
		return 1
	}
	return 0
}

func splitSemver(v string) ([3]int, string) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	var nums [3]int
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			nums[i] = n
		}
	}
	return nums, pre
}

// selectMacOSZipAsset picks the best .zip update asset for the current architecture.
func selectMacOSZipAsset(assets []githubAsset, arch string) (zipAsset *githubAsset, sumsAsset *githubAsset) {
	var universal, archMatch, anyZip *githubAsset
	for i := range assets {
		a := &assets[i]
		lower := strings.ToLower(a.Name)
		if lower == "sha256sums.txt" || lower == "sha256sums" {
			sumsAsset = a
			continue
		}
		if !strings.HasSuffix(lower, ".zip") {
			continue
		}
		if strings.Contains(lower, arch) {
			archMatch = a
		} else if strings.Contains(lower, "universal") {
			universal = a
		} else if anyZip == nil && !strings.Contains(lower, "amd64") && !strings.Contains(lower, "arm64") {
			anyZip = a
		}
	}
	switch {
	case archMatch != nil:
		return archMatch, sumsAsset
	case universal != nil:
		return universal, sumsAsset
	default:
		return anyZip, sumsAsset
	}
}

var releaseAssetHrefRe = regexp.MustCompile(`href="(/[^"]*/releases/download/[^"]+)"`)

func githubAPIToken() string {
	for _, key := range []string{"TASKPOD_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(key)); token != "" {
			return token
		}
	}
	return ""
}

func fetchLatestGitHubRelease(ctx context.Context, client *http.Client, apiBaseURL, webBaseURL, repo string) (githubRelease, error) {
	rel, err := fetchLatestGitHubReleaseFromAPI(ctx, client, apiBaseURL, repo)
	if err == nil {
		return rel, nil
	}
	fallback, fallbackErr := fetchLatestGitHubReleaseFromWeb(ctx, client, webBaseURL, repo)
	if fallbackErr == nil {
		return fallback, nil
	}
	return githubRelease{}, fmt.Errorf("%w（备用页面查询也失败: %v）", err, fallbackErr)
}

func fetchLatestGitHubReleaseFromAPI(ctx context.Context, client *http.Client, apiBaseURL, repo string) (githubRelease, error) {
	if strings.TrimSpace(apiBaseURL) == "" {
		apiBaseURL = "https://api.github.com"
	}
	url := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(apiBaseURL, "/"), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TaskPod-Updater")
	if token := githubAPIToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return githubRelease{}, fmt.Errorf("连接 GitHub 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return githubRelease{}, errors.New("未找到可用的 GitHub Release（仓库可能尚未发布正式版本）")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return githubRelease{}, fmt.Errorf("查询更新失败: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&rel); err != nil {
		return githubRelease{}, fmt.Errorf("解析 Release 信息失败: %w", err)
	}
	return rel, nil
}

// fetchLatestGitHubReleaseFromWeb avoids the unauthenticated GitHub API rate limit by
// resolving the latest tag through the web redirect and reading the public asset list.
func fetchLatestGitHubReleaseFromWeb(ctx context.Context, client *http.Client, webBaseURL, repo string) (githubRelease, error) {
	webBaseURL = strings.TrimRight(strings.TrimSpace(webBaseURL), "/")
	if webBaseURL == "" {
		webBaseURL = "https://github.com"
	}
	base := webBaseURL + "/" + strings.Trim(repo, "/")

	tag, err := resolveLatestReleaseTag(ctx, client, base+"/releases/latest")
	if err != nil {
		return githubRelease{}, err
	}
	assets, err := fetchReleaseAssetsFromWeb(ctx, client, base, tag)
	if err != nil {
		return githubRelease{}, err
	}
	return githubRelease{
		TagName: tag,
		HTMLURL: base + "/releases/tag/" + url.PathEscape(tag),
		Assets:  assets,
	}, nil
}

func resolveLatestReleaseTag(ctx context.Context, client *http.Client, latestURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TaskPod-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("连接 GitHub 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("查询最新 Release 失败: HTTP %d", resp.StatusCode)
	}
	const marker = "/releases/tag/"
	idx := strings.LastIndex(resp.Request.URL.Path, marker)
	if idx < 0 {
		return "", errors.New("无法从 GitHub 页面解析最新版本标签")
	}
	tag, err := url.PathUnescape(resp.Request.URL.Path[idx+len(marker):])
	if err != nil || strings.TrimSpace(tag) == "" {
		return "", errors.New("无法从 GitHub 页面解析最新版本标签")
	}
	return strings.TrimSpace(tag), nil
}

func fetchReleaseAssetsFromWeb(ctx context.Context, client *http.Client, base, tag string) ([]githubAsset, error) {
	assetURL := base + "/releases/expanded_assets/" + url.PathEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TaskPod-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取更新包列表失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("获取更新包列表失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	origin := base
	if idx := strings.Index(base, "://"); idx >= 0 {
		if rest := base[idx+3:]; strings.Contains(rest, "/") {
			origin = base[:idx+3+strings.IndexByte(rest, '/')]
		}
	}
	seen := map[string]bool{}
	var assets []githubAsset
	for _, m := range releaseAssetHrefRe.FindAllStringSubmatch(string(data), -1) {
		href := html.UnescapeString(m[1])
		name := path.Base(href)
		if name == "" || name == "." || name == "/" || seen[name] {
			continue
		}
		seen[name] = true
		assets = append(assets, githubAsset{Name: name, BrowserDownloadURL: origin + href})
	}
	if len(assets) == 0 {
		return nil, errors.New("未在 GitHub Release 页面找到可用附件")
	}
	return assets, nil
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, sumsURL, targetAssetName string) (string, error) {
	if strings.TrimSpace(sumsURL) == "" {
		return "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TaskPod-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("下载校验文件失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 {
			fileName := strings.TrimPrefix(fields[1], "*")
			if fileName == targetAssetName || filepath.Base(fileName) == targetAssetName {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	return "", nil
}

func downloadFileWithSHA256(
	ctx context.Context,
	client *http.Client,
	downloadURL string,
	destPath string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		sha, retryable, err := downloadFileOnce(ctx, client, downloadURL, destPath, expectedSize, onProgress)
		if err == nil {
			return sha, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil || attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt) * 300 * time.Millisecond):
		}
	}
	return "", lastErr
}

func downloadFileOnce(
	ctx context.Context,
	client *http.Client,
	downloadURL string,
	destPath string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("User-Agent", "TaskPod-Updater")
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return "", true, fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return "", retryable, fmt.Errorf("下载更新包失败: HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", false, err
	}
	defer out.Close()

	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	lastReport := time.Time{}

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return "", false, err
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil && (time.Since(lastReport) >= 120*time.Millisecond || readErr == io.EOF) {
				onProgress(downloaded, total)
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", true, fmt.Errorf("读取更新包中断: %w", readErr)
		}
	}
	if err := out.Close(); err != nil {
		return "", false, err
	}
	if total > 0 && downloaded != total {
		return "", true, fmt.Errorf("下载更新包不完整（%d/%d 字节）", downloaded, total)
	}
	if onProgress != nil {
		onProgress(downloaded, total)
	}
	return hex.EncodeToString(hasher.Sum(nil)), true, nil
}

// installAppBundleFromZip extracts a macOS .zip release archive, verifies signature, and atomically replaces bundlePath.
func installAppBundleFromZip(zipPath, bundlePath string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("当前平台不支持自动替换安装")
	}
	parentDir := filepath.Dir(bundlePath)
	stageDir, err := os.MkdirTemp(parentDir, ".taskpod-update-")
	if err != nil {
		return fmt.Errorf("无法在应用目录创建临时目录（请检查权限）: %w", err)
	}
	defer os.RemoveAll(stageDir)

	if out, err := exec.Command("ditto", "-x", "-k", zipPath, stageDir).CombinedOutput(); err != nil {
		return fmt.Errorf("解压更新包失败: %s", strings.TrimSpace(string(out)))
	}

	newAppPath, err := findAppBundle(stageDir)
	if err != nil {
		return err
	}

	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", newAppPath).CombinedOutput(); err != nil {
		return fmt.Errorf("新版本签名校验失败: %s", strings.TrimSpace(string(out)))
	}
	_ = exec.Command("xattr", "-dr", "com.apple.quarantine", newAppPath).Run()

	backupPath := filepath.Join(parentDir, ".taskpod-backup-"+randomID()+".app")
	if err := os.Rename(bundlePath, backupPath); err != nil {
		return fmt.Errorf("备份当前应用失败: %w", err)
	}
	if err := os.Rename(newAppPath, bundlePath); err != nil {
		_ = os.Rename(backupPath, bundlePath)
		return fmt.Errorf("替换应用失败: %w", err)
	}
	_ = os.RemoveAll(backupPath)
	return nil
}

func findAppBundle(root string) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
			return filepath.Join(root, e.Name()), nil
		}
	}
	return "", errors.New("更新包中未找到 .app 应用目录")
}

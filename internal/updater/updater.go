package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// APIBaseURL allows overriding the GitHub API endpoint in unit tests.
var APIBaseURL = "https://api.github.com"

// ReleaseInfo summarizes the latest GitHub Release metadata.
type ReleaseInfo struct {
	TagName     string
	Name        string
	Body        string
	HTMLURL     string
	AssetName   string
	DownloadURL string
	ChecksumURL string
	PublishedAt string
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

// CompareSemver compares two version strings (optional leading "v" ignored).
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x > y {
			return 1
		}
		if x < y {
			return -1
		}
	}
	return 0
}

func parseSemverParts(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	if v == "" {
		return nil
	}
	raw := strings.Split(v, ".")
	parts := make([]int, 0, len(raw))
	for _, s := range raw {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			parts = append(parts, 0)
			continue
		}
		parts = append(parts, n)
	}
	return parts
}

// ParseSHA256Sums extracts the expected lowercase hex SHA-256 for filename from a SHA256SUMS.txt payload.
func ParseSHA256Sums(content, filename string) string {
	target := strings.ToLower(strings.TrimSpace(filename))
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		name := strings.ToLower(strings.TrimPrefix(fields[len(fields)-1], "*"))
		if name == target || strings.HasSuffix(name, "/"+target) {
			if len(hash) == 64 {
				return hash
			}
		}
	}
	return ""
}

// CheckLatest queries GitHub Releases for the latest version of repo (format: "owner/repo").
func CheckLatest(ctx context.Context, repo, currentVersion string) (*ReleaseInfo, bool, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" || !strings.Contains(repo, "/") {
		return nil, false, errors.New("请先填写有效的 GitHub 仓库路径（例如 owner/MsgArk）")
	}
	url := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(APIBaseURL, "/"), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MsgArk/"+strings.TrimSpace(currentVersion))

	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("连接 GitHub 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, false, errors.New("未找到已发布的 Release 版本（仓库可能尚未发布首个 tag）")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("GitHub API 返回异常状态: HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, false, fmt.Errorf("解析 Release 信息失败: %w", err)
	}

	info := &ReleaseInfo{
		TagName:     rel.TagName,
		Name:        rel.Name,
		Body:        rel.Body,
		HTMLURL:     rel.HTMLURL,
		PublishedAt: rel.PublishedAt,
	}
	for _, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		if strings.HasSuffix(lower, ".exe") {
			if info.DownloadURL == "" || strings.Contains(lower, "msgark") {
				info.AssetName = a.Name
				info.DownloadURL = a.BrowserDownloadURL
			}
		} else if lower == "sha256sums.txt" || strings.HasSuffix(lower, "sha256sums.txt") || lower == "checksums.txt" {
			info.ChecksumURL = a.BrowserDownloadURL
		}
	}
	hasUpdate := CompareSemver(rel.TagName, currentVersion) > 0
	return info, hasUpdate, nil
}

// DownloadAndVerify downloads rel.DownloadURL to dstPath and verifies SHA-256 if ChecksumURL is set.
func DownloadAndVerify(ctx context.Context, rel *ReleaseInfo, dstPath string, onProgress func(done, total int64)) error {
	if rel == nil || rel.DownloadURL == "" {
		return errors.New("当前 Release 未包含可下载的 .exe 资产")
	}
	client := &http.Client{Timeout: 5 * time.Minute}

	expectedHash := ""
	if rel.ChecksumURL != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.ChecksumURL, nil)
		if err == nil {
			req.Header.Set("User-Agent", "MsgArk-Updater")
			if resp, err := client.Do(req); err == nil {
				if resp.StatusCode == http.StatusOK {
					raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
					expectedHash = ParseSHA256Sums(string(raw), rel.AssetName)
				}
				resp.Body.Close()
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "MsgArk-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载更新失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("创建临时更新文件失败: %w", err)
	}
	h := sha256.New()
	total := resp.ContentLength
	var done int64
	buf := make([]byte, 32*1024)
	for {
		if ctx.Err() != nil {
			out.Close()
			_ = os.Remove(dstPath)
			return ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				_ = os.Remove(dstPath)
				return err
			}
			h.Write(buf[:n])
			done += int64(n)
			if onProgress != nil {
				onProgress(done, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			out.Close()
			_ = os.Remove(dstPath)
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dstPath)
		return err
	}

	actualHash := strings.ToLower(hex.EncodeToString(h.Sum(nil)))
	if expectedHash != "" && actualHash != expectedHash {
		_ = os.Remove(dstPath)
		return fmt.Errorf("安装包 SHA-256 校验失败（期望 %s，实际 %s）", expectedHash[:12], actualHash[:12])
	}
	return nil
}

// DownloadAndApply downloads the update, verifies checksum, atomically swaps the running Windows exe via .old, and spawns the new binary.
func DownloadAndApply(ctx context.Context, rel *ReleaseInfo, onProgress func(done, total int64)) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.Abs(exe)
	newPath := exe + ".new"
	oldPath := exe + ".old"

	if err := DownloadAndVerify(ctx, rel, newPath, onProgress); err != nil {
		return err
	}
	_ = os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("备份旧版程序失败: %w", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(oldPath, exe)
		return fmt.Errorf("替换新版程序失败: %w", err)
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("已替换成功，但自动启动新版失败，请手动打开 %s: %w", filepath.Base(exe), err)
	}
	return nil
}

// CleanupOldBinary removes leftover *.old executable created during a previous self-update.
func CleanupOldBinary() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	oldPath := exe + ".old"
	if _, err := os.Stat(oldPath); err == nil {
		_ = os.Remove(oldPath)
	}
}

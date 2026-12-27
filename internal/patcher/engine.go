package patcher

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type SupportStatus string

const (
	StatusInvalidPath SupportStatus = "invalid_path"
	StatusExact       SupportStatus = "exact"
	StatusPattern     SupportStatus = "pattern"
	StatusUnsupported SupportStatus = "unsupported"
)

type TargetInspection struct {
	Name              string
	FilePath          string
	BackupPath        string
	Version           string
	BackupVersion     string
	BackupExists      bool
	Status            SupportStatus
	AvailableFeatures []string
	InstalledFeatures []string
	Tips              []string
}

type InspectResult struct {
	AppKey            string
	InstallPath       string
	Version           string
	Status            SupportStatus
	StatusText        string
	BackupExists      bool
	BackupVersionOK   bool
	AvailableFeatures []string
	InstalledFeatures []string
	Tips              []string
	Targets           []TargetInspection
	Error             string
}

// AllTargetFilesExist checks whether all required target files exist under installPath.
func AllTargetFilesExist(cfg *AppConfig, installPath string) bool {
	if cfg == nil || strings.TrimSpace(installPath) == "" {
		return false
	}
	count := 0
	found := 0
	for _, info := range cfg.FileTargetInfos {
		if info == nil || info.Name == "WeChat.exe" {
			continue
		}
		count++
		p := info.ResolveTargetPath(installPath)
		if p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				found++
			}
		}
	}
	return count > 0 && found == count
}

func resolveVersion(info *TargetInfo, installPath, filePath string) string {
	if v, err := GetFileVersion(filePath); err == nil && v != "" {
		return v
	}
	if info.RelativePathForVersion != "" {
		vp := filepath.Join(installPath, info.RelativePathForVersion)
		if v, err := GetFileVersion(vp); err == nil && v != "" {
			return v
		}
	}
	if dv := info.ExtractVersionDirName(filePath); dv != "" {
		return dv
	}
	return ""
}

func sortedTargets(cfg *AppConfig) []*TargetInfo {
	keys := make([]string, 0, len(cfg.FileTargetInfos))
	for k := range cfg.FileTargetInfos {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*TargetInfo, 0, len(keys))
	for _, k := range keys {
		if cfg.FileTargetInfos[k] != nil {
			out = append(out, cfg.FileTargetInfos[k])
		}
	}
	return out
}

func findCommonInfo(cfg *AppConfig, fileName, version string) *CommonModifyInfo {
	if cfg.FileCommonModifyInfos == nil {
		return nil
	}
	list := cfg.FileCommonModifyInfos[fileName]
	for i := range list {
		if strings.TrimSpace(list[i].StartVersion) == "" && strings.TrimSpace(list[i].EndVersion) == "" {
			return &list[i]
		}
		if IsInVersionRange(version, list[i].StartVersion, list[i].EndVersion) {
			return &list[i]
		}
	}
	return nil
}

// Inspect evaluates target files, versions, backup state, and supported patch features.
func Inspect(appKey, installPath string, bag *Bag) InspectResult {
	res := InspectResult{
		AppKey:      appKey,
		InstallPath: strings.TrimSpace(installPath),
		Status:      StatusInvalidPath,
		StatusText:  "路径无效",
	}
	if bag == nil || bag.Apps == nil {
		res.Error = "补丁规则未加载"
		return res
	}
	cfg, ok := bag.Apps[appKey]
	if !ok || cfg == nil {
		res.Status = StatusUnsupported
		res.StatusText = "规则缺失"
		res.Error = "当前规则库不含此应用配置"
		return res
	}
	if !AllTargetFilesExist(cfg, res.InstallPath) {
		res.Error = "未在所选目录找到目标关键文件"
		return res
	}

	spec, _ := AppSpecByKey(appKey)
	exactCount := 0
	patternCount := 0
	activeCount := 0
	backupAll := true
	backupVerOK := true

	featureSet := make(map[string]struct{})
	installedSet := make(map[string]struct{})
	tipSet := make(map[string]struct{})

	for _, info := range sortedTargets(cfg) {
		fp := info.ResolveTargetPath(res.InstallPath)
		ver := resolveVersion(info, res.InstallPath, fp)
		if info.StartVersion != "" || info.EndVersion != "" {
			if !IsInVersionRange(ver, info.StartVersion, info.EndVersion) {
				continue
			}
		}
		activeCount++
		if spec.VersionFile == info.Name && res.Version == "" {
			res.Version = ver
		}
		bakPath := fp + ".h.bak"
		ti := TargetInspection{
			Name:       info.Name,
			FilePath:   fp,
			BackupPath: bakPath,
			Version:    ver,
			Status:     StatusUnsupported,
		}
		if st, err := os.Stat(bakPath); err == nil && !st.IsDir() {
			ti.BackupExists = true
			if bv, err := GetFileVersion(bakPath); err == nil {
				ti.BackupVersion = bv
			}
			if ver != "" && ti.BackupVersion != "" && ver != ti.BackupVersion {
				backupVerOK = false
			}
		} else {
			backupAll = false
		}

		// Exact version check
		exactHit := false
		if cfg.FileModifyInfos != nil {
			for _, mi := range cfg.FileModifyInfos[info.Name] {
				if mi.Version == ver && ver != "" {
					exactHit = true
					break
				}
			}
		}
		if exactHit {
			ti.Status = StatusExact
			exactCount++
			res.Targets = append(res.Targets, ti)
			continue
		}

		// Pattern check
		if cm := findCommonInfo(cfg, info.Name, ver); cm != nil {
			ti.Status = StatusPattern
			patternCount++
			ti.AvailableFeatures = cm.Categories()
			for _, c := range ti.AvailableFeatures {
				featureSet[c] = struct{}{}
			}
			for _, p := range cm.ReplacePatterns {
				if p.Tips != "" {
					tipSet[p.Tips] = struct{}{}
					ti.Tips = append(ti.Tips, p.Tips)
				}
			}
			if data, err := os.ReadFile(fp); err == nil {
				ti.InstalledFeatures = FindReplacedFunctions(data, cm.ReplacePatterns)
				for _, c := range ti.InstalledFeatures {
					installedSet[c] = struct{}{}
				}
			}
		}
		res.Targets = append(res.Targets, ti)
	}

	if res.Version == "" && len(res.Targets) > 0 {
		res.Version = res.Targets[0].Version
	}
	res.BackupExists = activeCount > 0 && backupAll
	res.BackupVersionOK = backupVerOK

	if activeCount == 0 {
		res.Status = StatusUnsupported
		res.StatusText = "版本不在支持范围"
		res.Error = "当前版本没有对应的目标文件配置"
		return res
	}
	if exactCount == activeCount {
		res.Status = StatusExact
		res.StatusText = "已支持（精确匹配）"
	} else if patternCount == activeCount {
		res.Status = StatusPattern
		res.StatusText = "已支持（特征匹配）"
	} else {
		res.Status = StatusUnsupported
		res.StatusText = "暂不支持"
		res.Error = fmt.Sprintf("当前版本 %s 暂无匹配补丁规则，可尝试更新规则库", res.Version)
	}

	for k := range featureSet {
		res.AvailableFeatures = append(res.AvailableFeatures, k)
	}
	sort.Strings(res.AvailableFeatures)
	for k := range installedSet {
		res.InstalledFeatures = append(res.InstalledFeatures, k)
	}
	sort.Strings(res.InstalledFeatures)
	for k := range tipSet {
		res.Tips = append(res.Tips, k)
	}
	sort.Strings(res.Tips)
	return res
}

func computeSHA1(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFileOverwrite(src, dst string) error {
	_ = os.Chmod(dst, 0o666)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func applyChangesToFile(path string, changes []Change) error {
	if len(changes) == 0 {
		return errors.New("变更内容为空")
	}
	_ = os.Chmod(path, 0o666)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, ch := range changes {
		if _, err := f.Seek(ch.Position, io.SeekStart); err != nil {
			return err
		}
		for _, b := range ch.Content {
			if b == Wildcard {
				if _, err := f.Seek(1, io.SeekCurrent); err != nil {
					return err
				}
				continue
			}
			if _, err := f.Write([]byte{b}); err != nil {
				return err
			}
		}
	}
	return nil
}

type preparedEditor struct {
	filePath   string
	backupPath string
	version    string
	changes    []Change
}

// ApplyPatch validates target binaries, creates .h.bak backups if needed, and applies patches atomically with rollback.
func ApplyPatch(appKey, installPath string, categories []string, bag *Bag) (string, error) {
	if bag == nil || bag.Apps == nil {
		return "", errors.New("补丁规则未加载")
	}
	cfg, ok := bag.Apps[appKey]
	if !ok || cfg == nil {
		return "", errors.New("未找到应用补丁配置")
	}
	if !AllTargetFilesExist(cfg, installPath) {
		return "", errors.New("安装目录无效，找不到目标文件")
	}

	catFilter := make(map[string]struct{}, len(categories))
	for _, c := range categories {
		catFilter[c] = struct{}{}
	}

	var editors []preparedEditor
	for _, info := range sortedTargets(cfg) {
		fp := info.ResolveTargetPath(installPath)
		ver := resolveVersion(info, installPath, fp)
		if info.StartVersion != "" || info.EndVersion != "" {
			if !IsInVersionRange(ver, info.StartVersion, info.EndVersion) {
				continue
			}
		}

		pe := preparedEditor{
			filePath:   fp,
			backupPath: fp + ".h.bak",
			version:    ver,
		}

		// Step 1: Try exact SHA1 match.
		fileSHA1, err := computeSHA1(fp)
		if err != nil {
			return "", fmt.Errorf("读取 %s 失败（请确认应用已退出并尝试管理员权限）: %w", info.Name, err)
		}
		var matchBefore, matchAfter *ModifyInfo
		var matchVersion bool
		if cfg.FileModifyInfos != nil {
			list := cfg.FileModifyInfos[info.Name]
			for i := range list {
				mi := &list[i]
				if strings.EqualFold(mi.SHA1After, fileSHA1) {
					matchAfter = mi
				} else if strings.EqualFold(mi.SHA1Before, fileSHA1) {
					matchBefore = mi
				}
				if mi.Version == ver && ver != "" {
					matchVersion = true
				}
			}
		}

		if matchBefore != nil {
			pe.changes = matchBefore.Changes
			editors = append(editors, pe)
			continue
		}
		if matchAfter != nil {
			return "", fmt.Errorf("%w: %s (%s)", ErrAlreadyInstalled, info.Name, ver)
		}

		// Step 2: Fall back to wildcard pattern matching.
		cm := findCommonInfo(cfg, info.Name, ver)
		if cm == nil || len(cm.ReplacePatterns) == 0 {
			if matchVersion {
				return "", fmt.Errorf("支持 %s (%s)，但文件 SHA1 校验不通过，可能已被其他补丁修改", info.Name, ver)
			}
			return "", fmt.Errorf("暂不支持文件 %s 版本 %s", info.Name, ver)
		}

		patterns := cm.ReplacePatterns
		if len(catFilter) > 0 {
			var filtered []ReplacePattern
			for _, p := range cm.ReplacePatterns {
				if _, ok := catFilter[p.Category]; ok {
					filtered = append(filtered, p)
				}
			}
			if len(filtered) == 0 {
				return "", errors.New("所选功能在当前版本无匹配特征")
			}
			patterns = filtered
		}

		content, err := os.ReadFile(fp)
		if err != nil {
			return "", fmt.Errorf("读取 %s 失败: %w", info.Name, err)
		}
		changes, err := FindChanges(content, patterns)
		if err != nil {
			return "", err
		}
		pe.changes = changes
		editors = append(editors, pe)
	}

	if len(editors) == 0 {
		return "", errors.New("当前版本没有对应的可修改目标文件")
	}

	// Step 3: Backup before modifying (preserve existing backup of same version).
	for _, ed := range editors {
		needBackup := true
		if st, err := os.Stat(ed.backupPath); err == nil && !st.IsDir() {
			if bv, err := GetFileVersion(ed.backupPath); err == nil && bv != "" && bv == ed.version {
				needBackup = false
			} else if ed.version == "" {
				needBackup = false
			}
		}
		if needBackup {
			if err := copyFileOverwrite(ed.filePath, ed.backupPath); err != nil {
				return "", fmt.Errorf("创建备份 %s 失败（请确认应用已退出并使用管理员权限）: %w", filepath.Base(ed.backupPath), err)
			}
		}
	}

	// Step 4: Apply writes with rollback.
	var patched []preparedEditor
	totalSites := 0
	for _, ed := range editors {
		if err := applyChangesToFile(ed.filePath, ed.changes); err != nil {
			for _, done := range patched {
				_ = copyFileOverwrite(done.backupPath, done.filePath)
			}
			return "", fmt.Errorf("写入补丁到 %s 失败（请确认应用已退出并使用管理员权限）: %w", filepath.Base(ed.filePath), err)
		}
		patched = append(patched, ed)
		totalSites += len(ed.changes)
	}

	return fmt.Sprintf("成功修补 %d 个文件，共 %d 处特征点（已自动保留 .h.bak 备份）", len(patched), totalSites), nil
}

// RestoreBackup restores all target files from their .h.bak backups.
func RestoreBackup(appKey, installPath string, bag *Bag) error {
	if bag == nil || bag.Apps == nil {
		return errors.New("补丁规则未加载")
	}
	cfg, ok := bag.Apps[appKey]
	if !ok || cfg == nil {
		return errors.New("未找到应用补丁配置")
	}
	restored := 0
	for _, info := range sortedTargets(cfg) {
		fp := info.ResolveTargetPath(installPath)
		if fp == "" {
			continue
		}
		bak := fp + ".h.bak"
		if st, err := os.Stat(bak); err != nil || st.IsDir() {
			continue
		}
		if err := copyFileOverwrite(bak, fp); err != nil {
			return fmt.Errorf("还原 %s 失败（请确认应用已退出并使用管理员权限）: %w", info.Name, err)
		}
		restored++
	}
	if restored == 0 {
		return errors.New("未找到可用的 .h.bak 备份文件")
	}
	return nil
}

// RemotePatchURLs lists mirror URLs for RevokeMsgPatcher 2.2 patch.json.
var RemotePatchURLs = []string{
	"https://revoke-msg.oss-cn-hangzhou.aliyuncs.com/2.2/patch.json",
	"https://cdn.jsdelivr.net/gh/huiyadanli/RevokeMsgPatcher@master/RevokeMsgPatcher.Assistant/Data/2.2/patch.json",
	"https://raw.githubusercontent.com/huiyadanli/RevokeMsgPatcher/master/RevokeMsgPatcher.Assistant/Data/2.2/patch.json",
}

// MergeBags returns a copy of base updated with apps and metadata from overlay,
// preserving apps (such as QQ/TIM) that are absent in newer remote payloads.
func MergeBags(base, overlay *Bag) *Bag {
	if base == nil {
		return overlay.Clone()
	}
	merged := base.Clone()
	if merged.Apps == nil {
		merged.Apps = make(map[string]*AppConfig)
	}
	if overlay == nil {
		return merged
	}
	for k, v := range overlay.Apps {
		if v != nil {
			merged.Apps[k] = v
		}
	}
	if overlay.LatestVersion != "" {
		merged.LatestVersion = overlay.LatestVersion
	}
	if overlay.PatchVersion > 0 {
		merged.PatchVersion = overlay.PatchVersion
	}
	if overlay.Notice != "" {
		merged.Notice = overlay.Notice
		merged.NoticeUrl = overlay.NoticeUrl
	}
	return merged
}

// FetchRemotePatch downloads the latest patch.json from the first reachable mirror and merges it with current.
func FetchRemotePatch(ctx context.Context, current *Bag) (*Bag, string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	var lastErr error
	for _, u := range RemotePatchURLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "MsgArk/1.0")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
			continue
		}
		var remote Bag
		if err := json.Unmarshal(body, &remote); err != nil {
			lastErr = err
			continue
		}
		if len(remote.Apps) == 0 {
			lastErr = errors.New("返回数据不含 Apps 配置")
			continue
		}
		return MergeBags(current, &remote), u, nil
	}
	if lastErr == nil {
		lastErr = errors.New("所有规则镜像均不可达")
	}
	return nil, "", fmt.Errorf("在线更新规则失败: %w", lastErr)
}

// LoadLocalPatch loads a user-supplied patch.json and merges it with current.
func LoadLocalPatch(path string, current *Bag) (*Bag, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var custom Bag
	if err := json.Unmarshal(data, &custom); err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if len(custom.Apps) == 0 {
		return nil, errors.New("规则文件不包含有效的 Apps 字段")
	}
	return MergeBags(current, &custom), nil
}

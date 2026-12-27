//go:build windows

package patcher

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func readRegString(root registry.Key, subkey, valueName string) string {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(val), `"`)
}

func logicalDrives() []string {
	var drives []string
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			drives = append(drives, root)
		}
	}
	return drives
}

func defaultInstallCandidates(rel string) []string {
	var out []string
	for _, d := range logicalDrives() {
		p1 := filepath.Join(d, "Program Files", rel)
		if info, err := os.Stat(p1); err == nil && info.IsDir() {
			out = append(out, p1)
		}
		p2 := filepath.Join(d, "Program Files (x86)", rel)
		if info, err := os.Stat(p2); err == nil && info.IsDir() {
			out = append(out, p2)
		}
	}
	return out
}

func newestMatchingSubdir(baseDir string, check func(string) bool) string {
	if baseDir == "" {
		return ""
	}
	if check(baseDir) {
		return baseDir
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return ""
	}
	type dirItem struct {
		path string
		mod  int64
	}
	var dirs []dirItem
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		full := filepath.Join(baseDir, e.Name())
		var mod int64
		if info, err := e.Info(); err == nil {
			mod = info.ModTime().UnixNano()
		}
		dirs = append(dirs, dirItem{path: full, mod: mod})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod > dirs[j].mod })
	for _, d := range dirs {
		if check(d.path) {
			return d.path
		}
	}
	return ""
}

// ResolveTargetPath resolves RelativePath against installPath, including {version} placeholders.
func (t *TargetInfo) ResolveTargetPath(installPath string) string {
	if installPath == "" || t.RelativePath == "" {
		return ""
	}
	if !strings.Contains(t.RelativePath, "{version}") {
		return filepath.Join(installPath, t.RelativePath)
	}
	idx := strings.Index(t.RelativePath, "{version}")
	prefix := t.RelativePath[:idx]
	searchDir := filepath.Join(installPath, prefix)
	entries, err := os.ReadDir(searchDir)
	if err != nil {
		return ""
	}
	var validDirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.Count(name, ".") >= 2 {
			validDirs = append(validDirs, name)
		}
	}
	if len(validDirs) == 0 {
		return ""
	}
	sort.Slice(validDirs, func(i, j int) bool {
		return CompareVersion(validDirs[i], validDirs[j]) > 0
	})
	rel := strings.Replace(t.RelativePath, "{version}", validDirs[0], 1)
	return filepath.Join(installPath, rel)
}

// ExtractVersionDirName returns the matched {version} directory name when applicable.
func (t *TargetInfo) ExtractVersionDirName(resolvedPath string) string {
	if !strings.Contains(t.RelativePath, "{version}") || resolvedPath == "" {
		return ""
	}
	// Walk upward comparing suffix length: simplest is scanning segments with >= 2 dots.
	dir := filepath.Dir(resolvedPath)
	for i := 0; i < 6; i++ {
		base := filepath.Base(dir)
		if strings.Count(base, ".") >= 2 {
			return base
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// FindInstallPath automatically detects the installation directory for an app.
func FindInstallPath(appKey string, cfg *AppConfig) string {
	if cfg == nil {
		return ""
	}
	exists := func(p string) bool { return AllTargetFilesExist(cfg, p) }

	switch appKey {
	case "Weixin":
		if u := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\Weixin`, "UninstallString"); u != "" {
			if found := newestMatchingSubdir(filepath.Dir(u), exists); found != "" {
				return found
			}
		}
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\Weixin`, "InstallLocation"); loc != "" {
			if found := newestMatchingSubdir(loc, exists); found != "" {
				return found
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "Weixin")) {
			if found := newestMatchingSubdir(c, exists); found != "" {
				return found
			}
		}
	case "Wechat":
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Wechat`, "InstallLocation"); loc != "" {
			if found := newestMatchingSubdir(loc, exists); found != "" {
				return found
			}
		}
		if u := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\WeChat`, "UninstallString"); u != "" {
			if found := newestMatchingSubdir(filepath.Dir(u), exists); found != "" {
				return found
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "WeChat")) {
			if found := newestMatchingSubdir(c, exists); found != "" {
				return found
			}
		}
	case "QQNT":
		if u := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\QQ`, "UninstallString"); u != "" {
			dir := filepath.Dir(u)
			if exists(dir) {
				return dir
			}
		}
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\QQNT`, "InstallLocation"); loc != "" {
			if exists(loc) {
				return loc
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "QQNT")) {
			if exists(c) {
				return c
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "QQ")) {
			if exists(c) {
				return c
			}
		}
	case "QQ":
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{052CFB79-9D62-42E3-8A15-DE66C2C97C3E}`, "InstallLocation"); loc != "" {
			if exists(loc) {
				return loc
			}
		}
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\{052CFB79-9D62-42E3-8A15-DE66C2C97C3E}`, "InstallLocation"); loc != "" {
			if exists(loc) {
				return loc
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "QQ")) {
			if exists(c) {
				return c
			}
		}
	case "TIM":
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\TIM`, "InstallLocation"); loc != "" {
			if exists(loc) {
				return loc
			}
		}
		if loc := readRegString(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\TIM`, "InstallLocation"); loc != "" {
			if exists(loc) {
				return loc
			}
		}
		for _, c := range defaultInstallCandidates(filepath.Join("Tencent", "TIM")) {
			if exists(c) {
				return c
			}
		}
	}
	return ""
}

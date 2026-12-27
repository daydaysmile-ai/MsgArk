package storage

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// AccountDir represents a discovered WeChat 3.x or 4.x account data directory.
type AccountDir struct {
	ID          string
	DisplayName string
	Version     string // "3.x", "4.x", "自定义"
	Path        string
}

func readFileSaveRootFromRegistry(subkey, value string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(value)
	if err != nil {
		return ""
	}
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "MyDocument:") || v == "" {
		return ""
	}
	return v
}

func isIgnoredAccountFolder(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "all users", "all_users", "applet", "bak", "backup", "backupfiles", "wmpf", "xplugin", "temp", "cache", "wechat files", "xwechat_files":
		return true
	}
	return false
}

func canonicalDirKey(path string) string {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	return strings.ToLower(cleaned)
}

// readWeChat4ConfigRoots reads custom data root paths configured by WeChat 4.x
// under %AppData%\Tencent\xwechat\config\*.ini.
func readWeChat4ConfigRoots(appDataDir string) []string {
	if appDataDir == "" {
		appDataDir, _ = os.UserConfigDir()
	}
	if appDataDir == "" {
		return nil
	}
	cfgDir := filepath.Join(appDataDir, "Tencent", "xwechat", "config")
	entries, err := os.ReadDir(cfgDir)
	if err != nil {
		return nil
	}
	var roots []string
	seen := make(map[string]struct{})
	add := func(p string) {
		key := strings.ToLower(filepath.Clean(p))
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		roots = append(roots, filepath.Clean(p))
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".ini") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(cfgDir, e.Name()))
		if err != nil {
			continue
		}
		txt := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
		if txt == "" || strings.EqualFold(txt, "MyDocument:") {
			continue
		}
		add(filepath.Join(txt, "xwechat_files"))
		add(txt)
	}
	return roots
}

func formatAccountDisplayName(id, version, fullPath string) string {
	vol := strings.ToUpper(filepath.VolumeName(fullPath))
	if vol != "" {
		return id + " [" + version + " · " + vol + "]"
	}
	return id + " [" + version + "]"
}

// DiscoverAccounts scans standard Windows paths, registry keys, and xwechat config files
// for WeChat 4.x and 3.x account data folders.
func DiscoverAccounts() []AccountDir {
	home, _ := os.UserHomeDir()
	docs := filepath.Join(home, "Documents")

	var v4Roots []string
	var v3Roots []string

	// WeChat 4.x custom config ini files (%AppData%\Tencent\xwechat\config\*.ini)
	v4Roots = append(v4Roots, readWeChat4ConfigRoots("")...)
	// WeChat 4.x registry (some builds store FileSavePath here)
	if r := readFileSaveRootFromRegistry(`Software\Tencent\Weixin`, "FileSavePath"); r != "" {
		v4Roots = append(v4Roots, filepath.Join(r, "xwechat_files"), r)
	}

	// WeChat 3.x registry / config
	var baseSaveRoots []string
	if r := readFileSaveRootFromRegistry(`Software\Tencent\WeChat`, "FileSavePath"); r != "" {
		baseSaveRoots = append(baseSaveRoots, r)
	}
	if home != "" {
		cfgPath := filepath.Join(home, "AppData", "Roaming", "Tencent", "WeChat", "All Users", "config", "3ebffe94.ini")
		if raw, err := os.ReadFile(cfgPath); err == nil {
			txt := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
			if txt != "" && !strings.EqualFold(txt, "MyDocument:") {
				baseSaveRoots = append(baseSaveRoots, txt)
			}
		}
	}
	for _, r := range baseSaveRoots {
		v3Roots = append(v3Roots, filepath.Join(r, "WeChat Files"), r)
		// Also probe sibling xwechat_files in case user upgraded in-place to 4.x.
		v4Roots = append(v4Roots, filepath.Join(r, "xwechat_files"))
	}

	if docs != "" {
		v4Roots = append(v4Roots, filepath.Join(docs, "xwechat_files"))
		v3Roots = append(v3Roots, filepath.Join(docs, "WeChat Files"))
	}

	var out []AccountDir
	seen := make(map[string]struct{})
	seenDisplay := make(map[string]int)
	addRoot := func(root, version string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || isIgnoredAccountFolder(e.Name()) {
				continue
			}
			full := filepath.Join(root, e.Name())
			key := canonicalDirKey(full)
			if _, ok := seen[key]; ok {
				continue
			}
			if looksLikeAccountDir(full, version) {
				seen[key] = struct{}{}
				display := formatAccountDisplayName(e.Name(), version, full)
				seenDisplay[display]++
				if seenDisplay[display] > 1 {
					parent := filepath.Base(filepath.Dir(full))
					display = formatAccountDisplayName(e.Name(), version, full) + " (" + parent + ")"
				}
				out = append(out, AccountDir{
					ID:          e.Name(),
					DisplayName: display,
					Version:     version,
					Path:        full,
				})
			}
		}
	}

	for _, r := range v4Roots {
		addRoot(r, "4.x")
	}
	for _, r := range v3Roots {
		addRoot(r, "3.x")
	}
	return out
}

func looksLikeAccountDir(dir, version string) bool {
	if version == "4.x" {
		for _, sub := range []string{"db_storage", "msg", "cache"} {
			if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
				return true
			}
		}
		return false
	}
	for _, sub := range []string{"FileStorage", "Msg", "Applet"} {
		if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

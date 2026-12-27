package patcher

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// CachedPatchPath returns the persistent user-level rule cache path under %AppData%\MsgArk\patch.json.
func CachedPatchPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "MsgArk", "patch.json")
}

// SaveCachedBag writes bag to %AppData%\MsgArk\patch.json so updates persist across restarts.
func SaveCachedBag(bag *Bag) error {
	if bag == nil {
		return nil
	}
	p := CachedPatchPath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(bag, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// LoadInitialBag loads the embedded rules, or the cached rules if they are at least as new.
func LoadInitialBag() (*Bag, string, error) {
	embedded, err := LoadEmbeddedBag()
	if err != nil {
		return nil, "", err
	}
	if p := CachedPatchPath(); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var cached Bag
			if json.Unmarshal(raw, &cached) == nil && len(cached.Apps) > 0 && cached.PatchVersion >= embedded.PatchVersion {
				return MergeBags(embedded, &cached), "本地缓存规则（" + p + "）", nil
			}
		}
	}
	return embedded, "内置合并规则（2.2 + 2.1）", nil
}

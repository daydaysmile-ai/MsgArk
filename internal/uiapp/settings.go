package uiapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CleanupRecord captures one completed cleanup/archive operation for the history log.
type CleanupRecord struct {
	Time       string `json:"time"`
	Action     string `json:"action"`
	Detail     string `json:"detail"`
	Count      int    `json:"count"`
	FreedBytes int64  `json:"freed_bytes"`
}

// AppSettings stores persistent user preferences, whitelist rules, and cleanup history.
type AppSettings struct {
	ShortcutPrompted   bool            `json:"shortcut_prompted"`
	CloseToTray        bool            `json:"close_to_tray"`
	AutoCheckRules     bool            `json:"auto_check_rules"`
	BackupReminderDays int             `json:"backup_reminder_days"`
	LastBackupUnix     int64           `json:"last_backup_unix"`
	Whitelist          []string        `json:"whitelist,omitempty"`
	CleanupHistory     []CleanupRecord `json:"cleanup_history,omitempty"`
}

func defaultSettings() AppSettings {
	return AppSettings{
		AutoCheckRules:     true,
		BackupReminderDays: 0,
	}
}

// DefaultSettingsPath returns %AppData%\MsgArk\settings.json.
func DefaultSettingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "MsgArk", "settings.json")
}

// LoadSettings reads settings from path, returning defaults if missing or invalid.
func LoadSettings(path string) AppSettings {
	s := defaultSettings()
	if path == "" {
		return s
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// SaveSettings atomically persists settings to path.
func SaveSettings(path string, s AppSettings) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// AddWhitelist adds a path or relative path to the exclusion list if absent.
func (s *AppSettings) AddWhitelist(rule string) bool {
	rule = strings.TrimSpace(filepath.Clean(rule))
	if rule == "" || rule == "." {
		return false
	}
	lower := strings.ToLower(rule)
	for _, existing := range s.Whitelist {
		if strings.ToLower(filepath.Clean(existing)) == lower {
			return false
		}
	}
	s.Whitelist = append(s.Whitelist, rule)
	return true
}

// RemoveWhitelist removes the entry at index idx.
func (s *AppSettings) RemoveWhitelist(idx int) {
	if idx < 0 || idx >= len(s.Whitelist) {
		return
	}
	s.Whitelist = append(s.Whitelist[:idx], s.Whitelist[idx+1:]...)
}

// RecordCleanup prepends a history entry (capped at 80 entries).
func (s *AppSettings) RecordCleanup(action, detail string, count int, freed int64) {
	rec := CleanupRecord{
		Time:       time.Now().Format("2006-01-02 15:04:05"),
		Action:     action,
		Detail:     detail,
		Count:      count,
		FreedBytes: freed,
	}
	s.CleanupHistory = append([]CleanupRecord{rec}, s.CleanupHistory...)
	if len(s.CleanupHistory) > 80 {
		s.CleanupHistory = s.CleanupHistory[:80]
	}
}

// TotalFreedBytes sums freed bytes across all recorded cleanup entries.
func (s *AppSettings) TotalFreedBytes() int64 {
	var total int64
	for _, r := range s.CleanupHistory {
		total += r.FreedBytes
	}
	return total
}

// BackupOverdueDays returns how many days have elapsed since the last backup and whether the reminder is due.
func (s *AppSettings) BackupOverdueDays() (int, bool) {
	if s.BackupReminderDays <= 0 {
		return 0, false
	}
	if s.LastBackupUnix <= 0 {
		return 0, true
	}
	days := int(time.Since(time.Unix(s.LastBackupUnix, 0)).Hours() / 24)
	return days, days >= s.BackupReminderDays
}

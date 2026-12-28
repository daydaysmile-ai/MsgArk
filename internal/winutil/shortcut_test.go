//go:build windows

package winutil

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

var lnkHeaderMagic = []byte{0x4C, 0x00, 0x00, 0x00}

func assertValidShortcutFile(t *testing.T, lnkPath string) {
	t.Helper()
	data, err := os.ReadFile(lnkPath)
	if err != nil {
		t.Fatalf("read shortcut %q failed: %v", lnkPath, err)
	}
	if len(data) < 76 || !bytes.HasPrefix(data, lnkHeaderMagic) {
		t.Fatalf("shortcut %q missing valid Shell Link header (len=%d)", lnkPath, len(data))
	}
}

func TestDesktopDirExists(t *testing.T) {
	dir, err := DesktopDir()
	if err != nil {
		t.Fatalf("DesktopDir failed: %v", err)
	}
	if dir == "" {
		t.Fatalf("expected non-empty desktop path")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		t.Fatalf("desktop path %q does not exist or is not a dir: %v", dir, err)
	}
}

func TestCreateShortcutAtTempDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "MsgArk.exe")
	if err := os.WriteFile(target, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "MsgArk 信舟.lnk")
	if err := CreateShortcutAt(lnk, target, dir, "MsgArk Test"); err != nil {
		t.Fatalf("CreateShortcutAt failed: %v", err)
	}
	assertValidShortcutFile(t, lnk)
}

func TestCreateShortcutAtUnicodePaths(t *testing.T) {
	// Include characters outside both CP1252 (en-US) and CP936 (zh-CN) so ANSI
	// codepage regressions fail regardless of the host Windows locale.
	dir := filepath.Join(t.TempDir(), "信舟_ทดสอบ_テスト")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "MsgArk_信舟_กข.exe")
	if err := os.WriteFile(target, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "MsgArk 信舟 กข.lnk")
	desc := "MsgArk 信舟 — 防撤回 · ทดสอบ · テスト"
	if err := CreateShortcutAt(lnk, target, dir, desc); err != nil {
		t.Fatalf("CreateShortcutAt Unicode failed: %v", err)
	}
	assertValidShortcutFile(t, lnk)
}

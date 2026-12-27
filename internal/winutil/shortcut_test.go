//go:build windows

package winutil

import (
	"os"
	"path/filepath"
	"testing"
)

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
	st, err := os.Stat(lnk)
	if err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty shortcut file at %q: err=%v", lnk, err)
	}
}

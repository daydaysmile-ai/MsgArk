//go:build windows

package winutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const DesktopShortcutName = "MsgArk 信舟.lnk"

// DesktopDir returns the current user's real Windows Desktop directory
// (properly handling OneDrive or redirected Desktop folders).
func DesktopDir() (string, error) {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0); err == nil && strings.TrimSpace(p) != "" {
		return filepath.Clean(p), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Desktop"), nil
}

// DesktopShortcutPath returns the full path to the MsgArk desktop shortcut.
func DesktopShortcutPath() (string, error) {
	dir, err := DesktopDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, DesktopShortcutName), nil
}

// DesktopShortcutExists reports whether the MsgArk desktop shortcut already exists.
func DesktopShortcutExists() bool {
	p, err := DesktopShortcutPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// CreateShortcutAt creates a Windows .lnk shortcut pointing to targetExe without showing a console window.
func CreateShortcutAt(lnkPath, targetExe, workDir, description string) error {
	if strings.TrimSpace(lnkPath) == "" || strings.TrimSpace(targetExe) == "" {
		return fmt.Errorf("快捷方式路径或目标程序为空")
	}
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}
	if workDir == "" {
		workDir = filepath.Dir(targetExe)
	}
	// Read parameters from environment variables so Unicode names, spaces, and quotes never break escaping.
	const script = `$ws = New-Object -ComObject WScript.Shell; ` +
		`$sc = $ws.CreateShortcut($env:MSGARK_LNK); ` +
		`$sc.TargetPath = $env:MSGARK_EXE; ` +
		`$sc.WorkingDirectory = $env:MSGARK_DIR; ` +
		`$sc.Description = $env:MSGARK_DESC; ` +
		`$sc.IconLocation = "$($env:MSGARK_EXE),0"; ` +
		`$sc.Save()`

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(),
		"MSGARK_LNK="+lnkPath,
		"MSGARK_EXE="+targetExe,
		"MSGARK_DIR="+workDir,
		"MSGARK_DESC="+description,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("创建快捷方式失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// CreateDesktopShortcut creates "MsgArk 信舟.lnk" on the user's Desktop pointing to the current executable.
func CreateDesktopShortcut() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, _ = filepath.Abs(exe)
	lnkPath, err := DesktopShortcutPath()
	if err != nil {
		return "", err
	}
	if err := CreateShortcutAt(lnkPath, exe, filepath.Dir(exe), "MsgArk 信舟 — 防撤回 · 多开 · 聊天数据管理"); err != nil {
		return "", err
	}
	return lnkPath, nil
}

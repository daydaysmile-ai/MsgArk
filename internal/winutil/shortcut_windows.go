//go:build windows

package winutil

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const DesktopShortcutName = "MsgArk 信舟.lnk"

var procCoCreateInstance = modOle32.NewProc("CoCreateInstance")

const (
	clsctxInprocServer = 0x1
	rpcEChangedMode    = 0x80010106
)

var (
	clsidShellLink = windows.GUID{
		Data1: 0x00021401,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIShellLinkW = windows.GUID{
		Data1: 0x000214F9,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidIPersistFile = windows.GUID{
		Data1: 0x0000010B,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
)

type iShellLinkWVtbl struct {
	QueryInterface      uintptr // 0
	AddRef              uintptr // 1
	Release             uintptr // 2
	GetPath             uintptr // 3
	GetIDList           uintptr // 4
	SetIDList           uintptr // 5
	GetDescription      uintptr // 6
	SetDescription      uintptr // 7
	GetWorkingDirectory uintptr // 8
	SetWorkingDirectory uintptr // 9
	GetArguments        uintptr // 10
	SetArguments        uintptr // 11
	GetHotkey           uintptr // 12
	SetHotkey           uintptr // 13
	GetShowCmd          uintptr // 14
	SetShowCmd          uintptr // 15
	GetIconLocation     uintptr // 16
	SetIconLocation     uintptr // 17
	SetRelativePath     uintptr // 18
	Resolve             uintptr // 19
	SetPath             uintptr // 20
}

type iShellLinkW struct {
	vtbl *iShellLinkWVtbl
}

type iPersistFileVtbl struct {
	QueryInterface uintptr // 0
	AddRef         uintptr // 1
	Release        uintptr // 2
	GetClassID     uintptr // 3
	IsDirty        uintptr // 4
	Load           uintptr // 5
	Save           uintptr // 6
	SaveCompleted  uintptr // 7
	GetCurFile     uintptr // 8
}

type iPersistFile struct {
	vtbl *iPersistFileVtbl
}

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

// CreateShortcutAt creates a Windows .lnk shortcut pointing to targetExe using
// native UTF-16 COM (IShellLinkW + IPersistFile), avoiding ANSI codepage issues
// and spawning no helper processes.
func CreateShortcutAt(lnkPath, targetExe, workDir, description string) error {
	if strings.TrimSpace(lnkPath) == "" || strings.TrimSpace(targetExe) == "" {
		return fmt.Errorf("快捷方式路径或目标程序为空")
	}
	lnkPath = filepath.Clean(lnkPath)
	if abs, err := filepath.Abs(lnkPath); err == nil {
		lnkPath = abs
	}
	targetExe = filepath.Clean(targetExe)
	if abs, err := filepath.Abs(targetExe); err == nil {
		targetExe = abs
	}
	if strings.TrimSpace(workDir) == "" {
		workDir = filepath.Dir(targetExe)
	} else {
		workDir = filepath.Clean(workDir)
		if abs, err := filepath.Abs(workDir); err == nil {
			workDir = abs
		}
	}
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}

	lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		return fmt.Errorf("快捷方式路径编码失败: %w", err)
	}
	targetPtr, err := windows.UTF16PtrFromString(targetExe)
	if err != nil {
		return fmt.Errorf("目标程序路径编码失败: %w", err)
	}
	workDirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return fmt.Errorf("工作目录路径编码失败: %w", err)
	}
	var descPtr *uint16
	if description != "" {
		descPtr, err = windows.UTF16PtrFromString(description)
		if err != nil {
			return fmt.Errorf("快捷方式描述编码失败: %w", err)
		}
	}

	// Run COM on a dedicated locked STA thread so initialization never
	// interferes with caller threads (e.g. UI or test threads).
	ch := make(chan error, 1)
	go func() {
		var callErr error
		defer func() {
			ch <- callErr
		}()

		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitApartment)
		if hr == 0 || hr == 1 {
			defer procCoUninitialize.Call()
		} else if uint32(hr) != rpcEChangedMode {
			callErr = fmt.Errorf("CoInitializeEx 失败 (0x%x)", uint32(hr))
			return
		}

		var sl *iShellLinkW
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidShellLink)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIShellLinkW)),
			uintptr(unsafe.Pointer(&sl)),
		)
		if int32(hr) < 0 || sl == nil {
			callErr = fmt.Errorf("CoCreateInstance(CLSID_ShellLink) 失败 (0x%x)", uint32(hr))
			return
		}
		defer syscall.SyscallN(sl.vtbl.Release, uintptr(unsafe.Pointer(sl)))

		if hr, _, _ = syscall.SyscallN(sl.vtbl.SetPath, uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(targetPtr))); int32(hr) < 0 {
			callErr = fmt.Errorf("IShellLinkW.SetPath 失败 (0x%x)", uint32(hr))
			return
		}
		if hr, _, _ = syscall.SyscallN(sl.vtbl.SetWorkingDirectory, uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(workDirPtr))); int32(hr) < 0 {
			callErr = fmt.Errorf("IShellLinkW.SetWorkingDirectory 失败 (0x%x)", uint32(hr))
			return
		}
		if descPtr != nil {
			if hr, _, _ = syscall.SyscallN(sl.vtbl.SetDescription, uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(descPtr))); int32(hr) < 0 {
				callErr = fmt.Errorf("IShellLinkW.SetDescription 失败 (0x%x)", uint32(hr))
				return
			}
		}
		if hr, _, _ = syscall.SyscallN(sl.vtbl.SetIconLocation, uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(targetPtr)), 0); int32(hr) < 0 {
			callErr = fmt.Errorf("IShellLinkW.SetIconLocation 失败 (0x%x)", uint32(hr))
			return
		}

		var pf *iPersistFile
		hr, _, _ = syscall.SyscallN(
			sl.vtbl.QueryInterface,
			uintptr(unsafe.Pointer(sl)),
			uintptr(unsafe.Pointer(&iidIPersistFile)),
			uintptr(unsafe.Pointer(&pf)),
		)
		if int32(hr) < 0 || pf == nil {
			callErr = fmt.Errorf("QueryInterface(IPersistFile) 失败 (0x%x)", uint32(hr))
			return
		}
		defer syscall.SyscallN(pf.vtbl.Release, uintptr(unsafe.Pointer(pf)))

		if hr, _, _ = syscall.SyscallN(pf.vtbl.Save, uintptr(unsafe.Pointer(pf)), uintptr(unsafe.Pointer(lnkPtr)), 1); int32(hr) < 0 {
			callErr = fmt.Errorf("IPersistFile.Save 失败 (0x%x)", uint32(hr))
			return
		}

		runtime.KeepAlive(lnkPtr)
		runtime.KeepAlive(targetPtr)
		runtime.KeepAlive(workDirPtr)
		runtime.KeepAlive(descPtr)
	}()

	return <-ch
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

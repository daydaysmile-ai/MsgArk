//go:build windows

package multiinstance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"msgark/internal/patcher"
	"msgark/internal/winutil"

	"golang.org/x/sys/windows"
)

var (
	modNtdll                     = windows.NewLazySystemDLL("ntdll.dll")
	procNtQuerySystemInformation = modNtdll.NewProc("NtQuerySystemInformation")
	procNtQueryObject            = modNtdll.NewProc("NtQueryObject")
)

const (
	systemHandleInformationClass = 16
	objectNameInformationClass   = 1
	statusInfoLengthMismatch     = 0xC0000004
	duplicateCloseSource         = 0x00000001
	duplicateSameAccess          = 0x00000002
	processDupHandle             = 0x0040
)

// systemHandleEntry matches Windows x64 SYSTEM_HANDLE_TABLE_ENTRY_INFO (24 bytes).
type systemHandleEntry struct {
	UniqueProcessID       uint16
	CreatorBackTrackIndex uint16
	ObjectTypeIndex       uint8
	HandleAttributes      uint8
	HandleValue           uint16
	Object                uintptr
	GrantedAccess         uint32
}

type unicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        *uint16
}

type objectNameInfo struct {
	Name unicodeString
}

// WeChatProcStatus represents a running WeChat/Weixin process and its mutex state.
type WeChatProcStatus struct {
	PID         uint32
	Name        string
	ExePath     string
	MutexClosed bool
	ClosedCount int
	LastError   string
}

// IsWeChatMutexName reports whether an NT object name matches a WeChat/Weixin
// single-instance identity mutex (covering both WeChat 3.x and Weixin 4.x).
func IsWeChatMutexName(name string) bool {
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	return strings.Contains(lower, "instance_identity_mutex_name")
}

// ListWeChatProcesses returns all running WeChat.exe and Weixin.exe processes.
func ListWeChatProcesses() ([]WeChatProcStatus, error) {
	procs, err := winutil.FindProcessesByNames([]string{"Weixin.exe", "WeChat.exe"})
	if err != nil {
		return nil, err
	}
	out := make([]WeChatProcStatus, 0, len(procs))
	for _, p := range procs {
		out = append(out, WeChatProcStatus{
			PID:     p.PID,
			Name:    p.Name,
			ExePath: p.ExePath,
		})
	}
	return out, nil
}

// AutoFindWeChatExecutables locates installed Weixin.exe and/or WeChat.exe binaries.
func AutoFindWeChatExecutables(bag *patcher.Bag) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(p string) {
		if p == "" {
			return
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return
		}
		key := strings.ToLower(filepath.Clean(p))
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, filepath.Clean(p))
	}

	if bag != nil && bag.Apps != nil {
		if dir := patcher.FindInstallPath("Weixin", bag.Apps["Weixin"]); dir != "" {
			add(filepath.Join(dir, "Weixin.exe"))
			add(filepath.Join(filepath.Dir(dir), "Weixin.exe"))
		}
		if dir := patcher.FindInstallPath("Wechat", bag.Apps["Wechat"]); dir != "" {
			add(filepath.Join(dir, "WeChat.exe"))
			add(filepath.Join(filepath.Dir(dir), "WeChat.exe"))
		}
	}
	// Common fallback locations
	for _, drive := range []string{`C:\`, `D:\`, `E:\`} {
		add(filepath.Join(drive, `Program Files\Tencent\Weixin\Weixin.exe`))
		add(filepath.Join(drive, `Program Files (x86)\Tencent\Weixin\Weixin.exe`))
		add(filepath.Join(drive, `Program Files\Tencent\WeChat\WeChat.exe`))
		add(filepath.Join(drive, `Program Files (x86)\Tencent\WeChat\WeChat.exe`))
	}
	return out
}

// LaunchInstance starts a new WeChat/Weixin executable instance.
func LaunchInstance(exePath string) error {
	if exePath == "" {
		return fmt.Errorf("未指定微信可执行文件路径")
	}
	if _, err := os.Stat(exePath); err != nil {
		return fmt.Errorf("找不到可执行文件: %w", err)
	}
	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	return cmd.Start()
}

func querySystemHandles() ([]systemHandleEntry, error) {
	size := uintptr(1 << 20) // 1 MiB initial
	var buf []byte
	for attempt := 0; attempt < 8; attempt++ {
		buf = make([]byte, size)
		var retLen uint32
		status, _, _ := procNtQuerySystemInformation.Call(
			systemHandleInformationClass,
			uintptr(unsafe.Pointer(&buf[0])),
			size,
			uintptr(unsafe.Pointer(&retLen)),
		)
		if uint32(status) == statusInfoLengthMismatch {
			if uintptr(retLen) > size {
				size = uintptr(retLen) + (256 << 10)
			} else {
				size *= 2
			}
			continue
		}
		if status != 0 {
			return nil, fmt.Errorf("NtQuerySystemInformation 失败: NTSTATUS=0x%X", uint32(status))
		}
		break
	}
	if len(buf) < int(unsafe.Sizeof(uintptr(0))) {
		return nil, fmt.Errorf("系统句柄缓冲区异常")
	}
	count := *(*uintptr)(unsafe.Pointer(&buf[0]))
	headerSize := unsafe.Sizeof(uintptr(0))
	entrySize := unsafe.Sizeof(systemHandleEntry{})
	maxPossible := (uintptr(len(buf)) - headerSize) / entrySize
	if count > maxPossible {
		count = maxPossible
	}
	out := make([]systemHandleEntry, count)
	if count > 0 {
		base := unsafe.Add(unsafe.Pointer(&buf[0]), headerSize)
		src := unsafe.Slice((*systemHandleEntry)(base), count)
		copy(out, src)
	}
	return out, nil
}

// queryObjectNameTimeout queries an object's NT name with a timeout guard
// to prevent NtQueryObject from blocking forever on synchronous named pipes.
func queryObjectNameTimeout(h windows.Handle, timeout time.Duration) (string, bool) {
	type result struct {
		name string
		ok   bool
	}
	ch := make(chan result, 1)
	go func() {
		size := uint32(1024)
		buf := make([]byte, size)
		var retLen uint32
		status, _, _ := procNtQueryObject.Call(
			uintptr(h),
			objectNameInformationClass,
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(size),
			uintptr(unsafe.Pointer(&retLen)),
		)
		if uint32(status) == statusInfoLengthMismatch && retLen > 0 && retLen < 64*1024 {
			size = retLen + 64
			buf = make([]byte, size)
			status, _, _ = procNtQueryObject.Call(
				uintptr(h),
				objectNameInformationClass,
				uintptr(unsafe.Pointer(&buf[0])),
				uintptr(size),
				uintptr(unsafe.Pointer(&retLen)),
			)
		}
		if status != 0 || len(buf) < int(unsafe.Sizeof(objectNameInfo{})) {
			ch <- result{}
			return
		}
		info := (*objectNameInfo)(unsafe.Pointer(&buf[0]))
		if info.Name.Buffer == nil || info.Name.Length == 0 {
			ch <- result{}
			return
		}
		nChars := info.Name.Length / 2
		slice := unsafe.Slice(info.Name.Buffer, nChars)
		ch <- result{name: windows.UTF16ToString(slice), ok: true}
	}()

	select {
	case r := <-ch:
		return r.name, r.ok
	case <-time.After(timeout):
		return "", false
	}
}

// CloseMutexHandles closes single-instance mutex handles held by the specified PID.
// Returns the number of handles closed.
func CloseMutexHandles(pid uint32) (int, error) {
	handles, err := querySystemHandles()
	if err != nil {
		return 0, err
	}
	hProc, err := windows.OpenProcess(processDupHandle, false, pid)
	if err != nil {
		return 0, fmt.Errorf("打开进程 %d 失败（请尝试管理员权限）: %w", pid, err)
	}
	defer windows.CloseHandle(hProc)

	curProc := windows.CurrentProcess()
	closed := 0
	for _, entry := range handles {
		if uint32(entry.UniqueProcessID) != pid {
			continue
		}
		var dup windows.Handle
		err := windows.DuplicateHandle(
			hProc,
			windows.Handle(entry.HandleValue),
			curProc,
			&dup,
			0,
			false,
			duplicateSameAccess,
		)
		if err != nil {
			continue
		}
		name, ok := queryObjectNameTimeout(dup, 120*time.Millisecond)
		_ = windows.CloseHandle(dup)
		if !ok || !IsWeChatMutexName(name) {
			continue
		}
		var dummy windows.Handle
		err = windows.DuplicateHandle(
			hProc,
			windows.Handle(entry.HandleValue),
			curProc,
			&dummy,
			0,
			false,
			duplicateCloseSource,
		)
		if err == nil {
			_ = windows.CloseHandle(dummy)
			closed++
		}
	}
	return closed, nil
}

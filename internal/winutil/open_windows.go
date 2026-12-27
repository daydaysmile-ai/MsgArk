//go:build windows

package winutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessInfo represents a running Windows process.
type ProcessInfo struct {
	PID     uint32
	Name    string
	ExePath string
}

// OpenInExplorer opens the folder in Windows Explorer.
func OpenInExplorer(path string) error {
	path = filepath.Clean(path)
	return exec.Command("explorer.exe", path).Start()
}

// RevealInExplorer opens Windows Explorer with the specific file highlighted.
func RevealInExplorer(filePath string) error {
	filePath = filepath.Clean(filePath)
	return exec.Command("explorer.exe", "/select,"+filePath).Start()
}

// OpenFileSafely opens non-executable files out-of-process via explorer.exe so
// COM/UWP shell handlers never pump messages inside the UI thread.
// For dangerous executable/script extensions, it reveals the file in Explorer
// instead of executing it and returns opened=false.
func OpenFileSafely(filePath string) (opened bool, err error) {
	filePath = filepath.Clean(filePath)
	if _, err := os.Stat(filePath); err != nil {
		return false, err
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".exe", ".msi", ".bat", ".cmd", ".ps1", ".vbs", ".js", ".jse", ".wsf", ".scr", ".com", ".pif", ".reg", ".hta":
		return false, RevealInExplorer(filePath)
	}
	if err := exec.Command("explorer.exe", filePath).Start(); err != nil {
		return false, err
	}
	return true, nil
}

// OpenRecycleBin opens the Windows Recycle Bin folder in Explorer.
func OpenRecycleBin() error {
	return exec.Command("explorer.exe", "shell:RecycleBinFolder").Start()
}

// OpenURL opens a URL using the default system browser.
func OpenURL(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// FindProcessesByNames returns all running processes matching any of the given exe names (case-insensitive).
func FindProcessesByNames(names []string) ([]ProcessInfo, error) {
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = struct{}{}
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, err
	}

	var out []ProcessInfo
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if _, ok := want[strings.ToLower(name)]; ok {
			pi := ProcessInfo{
				PID:  entry.ProcessID,
				Name: name,
			}
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID); err == nil {
				var buf [windows.MAX_PATH]uint16
				size := uint32(len(buf))
				if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err == nil {
					pi.ExePath = windows.UTF16ToString(buf[:size])
				}
				_ = windows.CloseHandle(h)
			}
			out = append(out, pi)
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out, nil
}

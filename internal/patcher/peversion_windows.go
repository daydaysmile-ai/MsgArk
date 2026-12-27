//go:build windows

package patcher

import (
	"encoding/binary"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modVersion              = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionSizeW = modVersion.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW = modVersion.NewProc("GetFileVersionInfoW")
	procVerQueryValueW      = modVersion.NewProc("VerQueryValueW")
)

const vsFixedFileInfoSize = 52

// GetFileVersion reads the PE VS_FIXEDFILEINFO file version string (a.b.c.d).
func GetFileVersion(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	pPath, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var handle uint32
	size, _, callErr := procGetFileVersionSizeW.Call(
		uintptr(unsafe.Pointer(pPath)),
		uintptr(unsafe.Pointer(&handle)),
	)
	if size == 0 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return "", fmt.Errorf("获取文件版本信息大小失败: %w", callErr)
		}
		return "", fmt.Errorf("文件不包含版本信息")
	}

	buf := make([]byte, size)
	ret, _, callErr := procGetFileVersionInfoW.Call(
		uintptr(unsafe.Pointer(pPath)),
		0,
		uintptr(size),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if ret == 0 {
		return "", fmt.Errorf("读取文件版本信息失败: %w", callErr)
	}

	subBlock, _ := windows.UTF16PtrFromString(`\`)
	var infoPtr *byte
	var infoLen uint32
	ret, _, callErr = procVerQueryValueW.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(subBlock)),
		uintptr(unsafe.Pointer(&infoPtr)),
		uintptr(unsafe.Pointer(&infoLen)),
	)
	if ret == 0 || infoPtr == nil || infoLen < vsFixedFileInfoSize {
		return "", fmt.Errorf("解析版本信息失败: %v", callErr)
	}

	raw := unsafe.Slice(infoPtr, vsFixedFileInfoSize)
	sig := binary.LittleEndian.Uint32(raw[0:4])
	if sig != 0xFEEF04BD {
		return "", fmt.Errorf("无效的版本信息签名")
	}
	ms := binary.LittleEndian.Uint32(raw[8:12])
	ls := binary.LittleEndian.Uint32(raw[12:16])
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&0xFFFF, ls>>16, ls&0xFFFF), nil
}

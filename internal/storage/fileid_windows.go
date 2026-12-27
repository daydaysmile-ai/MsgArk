//go:build windows

package storage

import "golang.org/x/sys/windows"

type physicalFileID struct {
	Vol uint32
	Idx uint64
}

func getPhysicalFileID(path string) (physicalFileID, bool) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return physicalFileID{}, false
	}
	h, err := windows.CreateFile(
		ptr,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return physicalFileID{}, false
	}
	defer windows.CloseHandle(h)

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return physicalFileID{}, false
	}
	idx := (uint64(info.FileIndexHigh) << 32) | uint64(info.FileIndexLow)
	return physicalFileID{Vol: info.VolumeSerialNumber, Idx: idx}, true
}

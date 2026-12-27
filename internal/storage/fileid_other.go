//go:build !windows

package storage

type physicalFileID struct {
	Vol uint32
	Idx uint64
}

func getPhysicalFileID(path string) (physicalFileID, bool) {
	return physicalFileID{}, false
}

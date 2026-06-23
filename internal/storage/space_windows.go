//go:build windows

package storage

import (
	"golang.org/x/sys/windows"
)

func checkDiskSpace(path string) (int64, error) {
	var freeBytes, totalBytes, totalFreeBytes uint64
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &freeBytes, &totalBytes, &totalFreeBytes); err != nil {
		return 0, err
	}
	return int64(freeBytes), nil
}

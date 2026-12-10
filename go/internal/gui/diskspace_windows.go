//go:build windows

package gui

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

type diskSpace struct {
	Total    uint64
	Free     uint64
	ReadOnly bool
}

func readDiskSpace(path string) (diskSpace, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return diskSpace{}, err
	}
	var freeToCaller, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeToCaller, &total, &free); err != nil {
		return diskSpace{}, err
	}
	return diskSpace{Total: total, Free: freeToCaller, ReadOnly: volumeReadOnly(path)}, nil
}

// volumeReadOnly asks the filesystem for FILE_READ_ONLY_VOLUME. A mounted
// Kindle can be visible and readable while every write fails; the USB panel
// must say so instead of only reporting free space.
func volumeReadOnly(path string) bool {
	if root := filepath.VolumeName(path); root != "" {
		path = root + string(filepath.Separator)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var flags uint32
	if err := windows.GetVolumeInformation(p, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false
	}
	return flags&windows.FILE_READ_ONLY_VOLUME != 0
}

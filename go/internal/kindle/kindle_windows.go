//go:build windows

package kindle

import "golang.org/x/sys/windows"

// findWindows enumerates logical drives in-process. The old implementation
// started PowerShell for a WMI query on every poll; because the GUI is linked
// with -H=windowsgui, each child console application flashed a DOS window.
// These Win32 calls return in sub-millisecond to low-millisecond time and
// never create a console.
//
// A Kindle that only appears as an MTP portable device has no volume label or
// drive letter, so it is still invisible here; that limitation is intrinsic to
// the USB mass-storage mode the app requires.
func findWindows() (Partition, bool) {
	mask, err := windows.GetLogicalDrives()
	if err != nil || mask == 0 {
		return Partition{}, false
	}
	drive, ok := kindleDriveFromMask(mask, func(letter byte) (string, bool) {
		root := string(rune(letter)) + `:\`
		path, err := windows.UTF16PtrFromString(root)
		if err != nil {
			return "", false
		}
		switch windows.GetDriveType(path) {
		case windows.DRIVE_UNKNOWN, windows.DRIVE_NO_ROOT_DIR, windows.DRIVE_REMOTE:
			// A disconnected network drive may block on a label query and
			// cannot be the locally attached Kindle volume.
			return "", false
		}
		var label [windows.MAX_PATH + 1]uint16
		if err := windows.GetVolumeInformation(path, &label[0], uint32(len(label)), nil, nil, nil, nil, 0); err != nil {
			return "", false
		}
		return windows.UTF16ToString(label[:]), true
	})
	if !ok {
		return Partition{}, false
	}
	return Partition{Mount: drive}, true
}

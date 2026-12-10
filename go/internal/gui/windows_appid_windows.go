//go:build windows

package gui

import (
	"syscall"
	"unsafe"
)

// setupWindowsAppID groups the taskbar entry under InkBridge instead of the
// generic Fyne/console identity.
func setupWindowsAppID() {
	proc := syscall.NewLazyDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")
	id, err := syscall.UTF16PtrFromString("com.robinhoo.inkbridge")
	if err != nil {
		return
	}
	_, _, _ = proc.Call(uintptr(unsafe.Pointer(id)))
}

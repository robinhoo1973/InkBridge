//go:build windows

package gui

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	dwmapi               = syscall.NewLazyDLL("dwmapi.dll")
	procFindWindowW      = user32.NewProc("FindWindowW")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")
)

// applyWindowsTitleBar asks DWM for the Windows 11 dark caption, rounded
// corners, and matching caption/text colors. Older Windows versions ignore
// the newer attributes and keep the native title bar.
func applyWindowsTitleBar(title string, dark bool) {
	go func() {
		for i := 0; i < 20; i++ {
			if hwnd := findWindow(title); hwnd != 0 {
				styleWindowsTitleBar(hwnd, dark)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
}

func findWindow(title string) uintptr {
	ptr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(ptr)))
	return hwnd
}

func styleWindowsTitleBar(hwnd uintptr, dark bool) {
	value := int32(0)
	if dark {
		value = 1
	}
	// DWMWA_USE_IMMERSIVE_DARK_MODE; 19 is the pre-20H1 attribute.
	dwmSet(hwnd, 20, unsafe.Pointer(&value), 4)
	dwmSet(hwnd, 19, unsafe.Pointer(&value), 4)
	// DWMWA_WINDOW_CORNER_PREFERENCE = DWMWCP_ROUND.
	corner := int32(2)
	dwmSet(hwnd, 33, unsafe.Pointer(&corner), 4)
	caption := uint32(0x002A170F) // #0f172a, COLORREF is BGR
	text := uint32(0x00EBE7E5)    // #e5e7eb
	if !dark {
		caption = 0x00F9F5F1 // #f1f5f9
		text = 0x0037291F    // #1f2937
	}
	dwmSet(hwnd, 35, unsafe.Pointer(&caption), 4)
	dwmSet(hwnd, 36, unsafe.Pointer(&text), 4)
}

func dwmSet(hwnd uintptr, attr uint32, value unsafe.Pointer, size uint32) {
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, uintptr(attr), uintptr(value), uintptr(size))
}

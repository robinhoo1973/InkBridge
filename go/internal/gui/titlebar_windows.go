//go:build windows

package gui

import (
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	dwmapi               = syscall.NewLazyDLL("dwmapi.dll")
	procFindWindowW      = user32.NewProc("FindWindowW")
	procEnumWindows      = user32.NewProc("EnumWindows")
	procGetWindowPID     = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetWindowTextW   = user32.NewProc("GetWindowTextW")
	procGetWindowTextLen = user32.NewProc("GetWindowTextLengthW")
	procGetCurrentPID    = kernel32.NewProc("GetCurrentProcessId")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")
)

// applyWindowsTitleBar asks DWM for the Windows 11 dark caption, rounded
// corners, matching caption/text colors, and a matching border. The window is
// found by process ID first: FindWindowW by title alone is brittle because the
// title carries the release version and can change after startup.
func applyWindowsTitleBar(title string, dark bool) {
	go func() {
		for i := 0; i < 30; i++ {
			if hwnd := findProcessWindow(); hwnd != 0 {
				styleWindowsTitleBar(hwnd, dark)
			} else if hwnd := findWindow(title); hwnd != 0 {
				styleWindowsTitleBar(hwnd, dark)
			}
			// DWM can reset attributes when the window is first activated or
			// the theme changes; reapply for a short window of time.
			if i >= 10 {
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

// findProcessWindow enumerates this process's visible top-level windows and
// returns the one whose title looks like the InkBridge window. A process can
// own helper windows (Fyne/GLFW), so title matching is preferred over "first".
func findProcessWindow() uintptr {
	pid, _, _ := procGetCurrentPID.Call()
	var best uintptr
	var bestScore int
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var windowPID uint32
		procGetWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
		if windowPID != uint32(pid) {
			return 1
		}
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		length, _, _ := procGetWindowTextLen.Call(hwnd)
		if length == 0 || length > 511 {
			return 1
		}
		buf := make([]uint16, length+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		text := syscall.UTF16ToString(buf)
		score := 0
		if strings.Contains(text, "InkBridge") || strings.Contains(text, "Kindle") || strings.Contains(text, "微信读书") {
			score += 100
		}
		if text != "" {
			score += len([]rune(text))
		}
		if score > bestScore {
			best, bestScore = hwnd, score
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return best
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
	// DWMWA_BORDER_COLOR: keep the 1px window border aligned with the caption.
	dwmSet(hwnd, 34, unsafe.Pointer(&caption), 4)
}

func dwmSet(hwnd uintptr, attr uint32, value unsafe.Pointer, size uint32) {
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, uintptr(attr), uintptr(value), uintptr(size))
}

func x11Available() bool               { return false }
func stripNativeTitlebar(uintptr) bool { return false }
func windowMinimize()                  {}
func windowToggleMaximize()            {}
func windowClose()                     {}
func windowStartMove() bool            { return false }
func windowStartResize(int)            {}
func windowResizeBy(int, int, int)     {}
func windowMoveBy(int, int)            {}
func windowIsMaximized() bool          { return false }

func windowBeginDrag()     {}
func windowFollowPointer() {}

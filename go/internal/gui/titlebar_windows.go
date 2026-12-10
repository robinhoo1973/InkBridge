//go:build windows

package gui

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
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
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procShowWindow       = user32.NewProc("ShowWindow")
	procIsZoomed         = user32.NewProc("IsZoomed")
	procIsIconic         = user32.NewProc("IsIconic")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procGetDpiForWindow  = user32.NewProc("GetDpiForWindow")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procCallWindowProc   = user32.NewProc("CallWindowProcW")
)

const (
	gwlStyle         = ^uintptr(15) // GWL_STYLE (-16)
	gwlWndProc       = ^uintptr(3)  // GWLP_WNDPROC (-4)
	wsCaption        = 0x00C00000
	wsThickFrame     = 0x00040000
	wsMinimizeBox    = 0x00020000
	wsMaximizeBox    = 0x00010000
	wsSysMenu        = 0x00080000
	swMinimize       = 6
	swMaximize       = 3
	swRestore        = 9
	swpNoSize        = 0x0001
	swpNoMove        = 0x0002
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	wmClose          = 0x0010
	wmLeftButtonDbl  = 0x0203
	wmLeftButtonDown = 0x0201
)

// windowsWindow is the main window whose caption was replaced by the Fyne
// titlebar. Windows has no per-window Go handle once the context callback
// returns, so keep it for the button/drag helpers.
var (
	windowsWindow      atomic.Uintptr
	windowsOldProc     atomic.Uintptr
	windowsDoubleClick atomic.Value // func()
	windowsLastClick   atomic.Int64
	windowsLastX       atomic.Int32
	windowsLastY       atomic.Int32
	windowsWndProc     = syscall.NewCallback(windowsWindowProc)
)

func windowsWindowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if msg == wmLeftButtonDown {
		x := int32(int16(uint16(lparam)))
		y := int32(int16(uint16(lparam >> 16)))
		if titlebarHit(hwnd, x, y) {
			// Pair clicks by screen position, not client position. Dragging
			// the window keeps the titlebar under the cursor, so a click
			// immediately after a drag would otherwise match the drag-start
			// click and toggle maximize.
			screenX, screenY := x, y
			var screen winPoint
			if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&screen))); ok != 0 {
				screenX, screenY = screen.X, screen.Y
			}
			now := time.Now().UnixNano()
			last := windowsLastClick.Load()
			near := abs32(screenX-windowsLastX.Load()) <= 8 && abs32(screenY-windowsLastY.Load()) <= 8
			if last != 0 && near && now-last <= int64(500*time.Millisecond) {
				windowsLastClick.Store(0)
				if fn, ok := windowsDoubleClick.Load().(func()); ok && fn != nil {
					fn()
					return 0
				}
			}
			windowsLastClick.Store(now)
			windowsLastX.Store(screenX)
			windowsLastY.Store(screenY)
		}
	}
	if msg == wmLeftButtonDbl {
		// Client-area double-click in the custom title strip.
		x := int32(int16(uint16(lparam)))
		y := int32(int16(uint16(lparam >> 16)))
		if titlebarHit(hwnd, x, y) {
			if fn, ok := windowsDoubleClick.Load().(func()); ok && fn != nil {
				fn()
				return 0
			}
		}
	}
	if old := windowsOldProc.Load(); old != 0 {
		r, _, _ := procCallWindowProc.Call(old, hwnd, msg, wparam, lparam)
		return r
	}
	return 0
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// windowScaleFactor converts Fyne logical units to physical pixels for this
// window. Use the canvas scale rather than re-deriving DPI/96: Fyne combines
// the monitor DPI with FYNE_SCALE/user settings and rounds the result, so the
// two can differ by a few pixels. DPI is only the startup fallback.
func windowScaleFactor(hwnd uintptr) float64 {
	if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
		for _, w := range app.Driver().AllWindows() {
			if w == nil || w.Canvas() == nil {
				continue
			}
			if scale := float64(w.Canvas().Scale()); scale > 0 {
				return scale
			}
		}
	}
	if procGetDpiForWindow.Find() == nil && hwnd != 0 {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi >= 96 {
			return float64(dpi) / 96
		}
	}
	return 1
}

func titlebarHit(hwnd uintptr, x, y int32) bool {
	if y < 0 {
		return false
	}
	scale := windowScaleFactor(hwnd)
	if y > int32(float64(titlebarHeight)*scale) {
		return false
	}
	var rect winRect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok != 0 {
		// Do not swallow double-clicks on the status chips or the
		// minimize/maximize/close buttons. The old 3*titleControlWidth covered
		// only the buttons, so a double-click on a chip both opened its menu
		// and maximized the window, while the second Fyne click was eaten.
		if float64(rect.Right-x) <= float64(titlebarRightClusterWidth)*scale {
			return false
		}
	}
	return true
}

func installNativeDoubleClick(fn func()) {
	nativeTitlebarDoubleClick.Store(true)
	windowsDoubleClick.Store(fn)
}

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

// Go's Windows callback table has a fixed number of slots, so the
// EnumWindows callback must be created once, not once per theme application.
var (
	findWindowMu    sync.Mutex
	enumWindowPID   uint32
	enumWindowBest  uintptr
	enumWindowScore int
	enumWindowProc  = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var windowPID uint32
		procGetWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
		if windowPID != enumWindowPID {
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
		if score > enumWindowScore {
			enumWindowBest, enumWindowScore = hwnd, score
		}
		return 1
	})
)

// findProcessWindow enumerates this process's visible top-level windows and
// returns the one whose title looks like the InkBridge window. A process can
// own helper windows (Fyne/GLFW), so title matching is preferred over "first".
func findProcessWindow() uintptr {
	pid, _, _ := procGetCurrentPID.Call()
	findWindowMu.Lock()
	defer findWindowMu.Unlock()
	enumWindowPID = uint32(pid)
	enumWindowBest = 0
	enumWindowScore = 0
	procEnumWindows.Call(enumWindowProc, 0)
	return enumWindowBest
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

func x11Available() bool { return false }

func stripNativeTitlebarContext(ctx any) bool {
	win, ok := ctx.(driver.WindowsWindowContext)
	if !ok || win.HWND == 0 {
		return false
	}
	return stripNativeTitlebarWindows(win.HWND)
}

// stripNativeTitlebarWindows removes the caption but keeps the resize frame,
// min/max boxes and system menu. GLFW owns the window procedure, so this only
// changes the style; the Fyne titlebar supplies the caption controls and the
// drag/resize helpers below replace the missing non-client behavior.
func stripNativeTitlebarWindows(hwnd uintptr) bool {
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlStyle)
	style &^= wsCaption
	style |= wsThickFrame | wsMinimizeBox | wsMaximizeBox | wsSysMenu
	procSetWindowLongPtr.Call(hwnd, gwlStyle, style)
	old, _, _ := procSetWindowLongPtr.Call(hwnd, gwlWndProc, windowsWndProc)
	windowsOldProc.Store(old)
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	windowsWindow.Store(hwnd)
	return true
}

func windowMinimizeSupported() bool { return true }

func windowMinimize() {
	if hwnd := windowsWindow.Load(); hwnd != 0 {
		procShowWindow.Call(hwnd, swMinimize)
	}
}

func windowToggleMaximize() {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return
	}
	if zoomed, _, _ := procIsZoomed.Call(hwnd); zoomed != 0 {
		procShowWindow.Call(hwnd, swRestore)
		return
	}
	procShowWindow.Call(hwnd, swMaximize)
}

func windowClose() {
	if hwnd := windowsWindow.Load(); hwnd != 0 {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func windowIsMaximized() bool {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return false
	}
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	return zoomed != 0
}

func windowIsMinimized() bool {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return false
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	return iconic != 0
}

func windowIsVisible() bool {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return false
	}
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	return visible != 0
}

type winPoint struct{ X, Y int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }

var (
	winDragMu    sync.Mutex
	winDragStart winPoint
	winDragRect  winRect
)

func windowBeginDrag() {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return
	}
	var pt winPoint
	var rect winRect
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
	winDragMu.Lock()
	winDragStart, winDragRect = pt, rect
	winDragMu.Unlock()
}

func windowFollowPointer() {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return
	}
	var pt winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	winDragMu.Lock()
	start, rect := winDragStart, winDragRect
	winDragMu.Unlock()
	procSetWindowPos.Call(hwnd, 0,
		uintptr(int(rect.Left)+int(pt.X-start.X)),
		uintptr(int(rect.Top)+int(pt.Y-start.Y)),
		0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

func windowResizeBy(dir, dx, dy int) {
	hwnd := windowsWindow.Load()
	if hwnd == 0 {
		return
	}
	var rect winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
	scale := windowScaleFactor(hwnd)
	dx = int(math.Round(float64(dx) * scale))
	dy = int(math.Round(float64(dy) * scale))
	x, y := int(rect.Left), int(rect.Top)
	w, h := int(rect.Right-rect.Left), int(rect.Bottom-rect.Top)
	left := dir == 0 || dir == 6 || dir == 7
	right := dir == 2 || dir == 3 || dir == 4
	top := dir == 0 || dir == 1 || dir == 2
	bottom := dir == 4 || dir == 5 || dir == 6
	if left {
		x += dx
		w -= dx
		if w < 480 {
			w = 480
			x = int(rect.Right) - w
		}
	} else if right {
		w += dx
		if w < 480 {
			w = 480
		}
	}
	if top {
		y += dy
		h -= dy
		if h < 360 {
			h = 360
			y = int(rect.Bottom) - h
		}
	} else if bottom {
		h += dy
		if h < 360 {
			h = 360
		}
	}
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		swpNoZOrder|swpNoActivate)
}

func windowStartMove() bool { return false }
func windowStartResize(int) {}

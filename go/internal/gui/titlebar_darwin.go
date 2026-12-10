//go:build darwin && cgo

package gui

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa

#import <Cocoa/Cocoa.h>

extern void inkTitlebarDoubleClick(void);

static id ink_mac_click_monitor;
static NSTimeInterval ink_mac_last_click_time;
static NSPoint ink_mac_last_click_pos;

static NSWindow *ink_mac_window(void *p) {
	return (__bridge NSWindow *)p;
}

static bool ink_mac_strip_titlebar(void *p) {
	NSWindow *w = ink_mac_window(p);
	if (!w) {
		return false;
	}
	w.styleMask = w.styleMask | NSWindowStyleMaskFullSizeContentView;
	w.titlebarAppearsTransparent = YES;
	w.titleVisibility = NSWindowTitleHidden;
	w.movableByWindowBackground = NO;
	[[w standardWindowButton:NSWindowCloseButton] setHidden:YES];
	[[w standardWindowButton:NSWindowMiniaturizeButton] setHidden:YES];
	[[w standardWindowButton:NSWindowZoomButton] setHidden:YES];
	w.hasShadow = YES;
	// Fyne's DoubleTapped is unreliable on drag surfaces; install a native
	// monitor for the title strip and consume the event so it fires once.
	if (ink_mac_click_monitor != nil) {
		[NSEvent removeMonitor:ink_mac_click_monitor];
	}
	ink_mac_click_monitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown
		handler:^NSEvent *(NSEvent *event) {
			if (event.window == w) {
				NSPoint p = [event locationInWindow];
				// Keep in sync with titlebarHeight and titlebarRightClusterWidth
				// in titlebar_ui.go. The x bound keeps a double-click on the
				// status chips or traffic controls from also zooming the window.
				if (p.y >= w.frame.size.height - 40 && p.x < w.frame.size.width - 282) {
					// Compare screen positions. A drag keeps the titlebar
					// under the pointer in window coordinates, but moves it
					// on screen; this prevents drag-start plus the following
					// click from being treated as a double-click.
					NSPoint screen = [NSEvent mouseLocation];
					NSTimeInterval now = [event timestamp];
					bool near = fabs(screen.x - ink_mac_last_click_pos.x) <= 8 &&
						fabs(screen.y - ink_mac_last_click_pos.y) <= 8;
					if (now - ink_mac_last_click_time <= 0.50 && near) {
						ink_mac_last_click_time = 0;
						inkTitlebarDoubleClick();
						return nil;
					}
					ink_mac_last_click_time = now;
					ink_mac_last_click_pos = screen;
				}
			}
			return event;
		}];
	return true;
}

static void ink_mac_minimize(void *p) {
	[ink_mac_window(p) miniaturize:nil];
}

static NSRect ink_mac_saved_frame;
static bool ink_mac_zoomed;

static void ink_mac_toggle_maximize(void *p) {
	NSWindow *w = ink_mac_window(p);
	// AppKit otherwise applies the window's default resize animation even
	// with animate:NO on some macOS versions.
	w.animationBehavior = NSWindowAnimationBehaviorNone;
	if (!ink_mac_zoomed) {
		ink_mac_saved_frame = w.frame;
		NSRect visible = w.screen.visibleFrame;
		[w setFrame:visible display:YES animate:NO];
		ink_mac_zoomed = true;
		return;
	}
	[w setFrame:ink_mac_saved_frame display:YES animate:NO];
	ink_mac_zoomed = false;
}

static void ink_mac_close(void *p) {
	[ink_mac_window(p) performClose:nil];
}

static bool ink_mac_is_maximized(void *p) {
	return ink_mac_zoomed;
}

static bool ink_mac_is_minimized(void *p) {
	NSWindow *w = ink_mac_window(p);
	return w ? [w isMiniaturized] : false;
}

static bool ink_mac_is_visible(void *p) {
	NSWindow *w = ink_mac_window(p);
	return w ? [w isVisible] : false;
}

static NSPoint ink_mac_drag_mouse;
static NSPoint ink_mac_drag_origin;

static void ink_mac_begin_drag(void *p) {
	NSWindow *w = ink_mac_window(p);
	ink_mac_drag_mouse = [NSEvent mouseLocation];
	ink_mac_drag_origin = w.frame.origin;
}

static void ink_mac_follow_pointer(void *p) {
	NSWindow *w = ink_mac_window(p);
	NSPoint mouse = [NSEvent mouseLocation];
	[w setFrameOrigin:NSMakePoint(
		ink_mac_drag_origin.x + (mouse.x - ink_mac_drag_mouse.x),
		ink_mac_drag_origin.y + (mouse.y - ink_mac_drag_mouse.y))];
}
*/
import "C"

import (
	"sync/atomic"
	"unsafe"

	"fyne.io/fyne/v2/driver"
)

var (
	macWindow      atomic.Uintptr
	macDoubleClick atomic.Value // func()
)

//export inkTitlebarDoubleClick
func inkTitlebarDoubleClick() {
	if fn, ok := macDoubleClick.Load().(func()); ok && fn != nil {
		fn()
	}
}

func installNativeDoubleClick(fn func()) {
	nativeTitlebarDoubleClick.Store(true)
	macDoubleClick.Store(fn)
}

// handlePointer converts the NSWindow handle supplied by Fyne into the
// pointer AppKit expects. Going through *uintptr keeps go vet's unsafeptr
// check quiet while preserving the exact bit pattern.
func handlePointer(h uintptr) unsafe.Pointer {
	if h == 0 {
		return nil
	}
	return *(*unsafe.Pointer)(unsafe.Pointer(&h))
}

func stripNativeTitlebarMac(nsWindow uintptr) bool {
	if nsWindow == 0 {
		return false
	}
	macWindow.Store(nsWindow)
	return bool(C.ink_mac_strip_titlebar(handlePointer(nsWindow)))
}

func stripNativeTitlebarContext(ctx any) bool {
	mac, ok := ctx.(driver.MacWindowContext)
	if !ok || mac.NSWindow == 0 {
		return false
	}
	return stripNativeTitlebarMac(mac.NSWindow)
}

func windowMinimizeSupported() bool { return true }

func windowMinimize() {
	if w := macWindow.Load(); w != 0 {
		C.ink_mac_minimize(handlePointer(w))
	}
}

func windowToggleMaximize() {
	if w := macWindow.Load(); w != 0 {
		C.ink_mac_toggle_maximize(handlePointer(w))
	}
}

func windowClose() {
	if w := macWindow.Load(); w != 0 {
		C.ink_mac_close(handlePointer(w))
	}
}

func windowIsMaximized() bool {
	if w := macWindow.Load(); w != 0 {
		return bool(C.ink_mac_is_maximized(handlePointer(w)))
	}
	return false
}

func windowIsMinimized() bool {
	if w := macWindow.Load(); w != 0 {
		return bool(C.ink_mac_is_minimized(handlePointer(w)))
	}
	return false
}

func windowIsVisible() bool {
	if w := macWindow.Load(); w != 0 {
		return bool(C.ink_mac_is_visible(handlePointer(w)))
	}
	return false
}

func windowBeginDrag() {
	if w := macWindow.Load(); w != 0 {
		C.ink_mac_begin_drag(handlePointer(w))
	}
}

func windowFollowPointer() {
	if w := macWindow.Load(); w != 0 {
		C.ink_mac_follow_pointer(handlePointer(w))
	}
}

func windowStartMove() bool        { return false }
func windowStartResize(int)        {}
func windowResizeBy(int, int, int) {}

func applyWindowsTitleBar(string, bool) {}
func x11Available() bool                { return false }

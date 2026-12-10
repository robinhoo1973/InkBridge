//go:build linux && cgo

package gui

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <X11/Xutil.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <unistd.h>

static Display *ink_dpy;
static Window ink_win;

// Xlib is not thread-safe. Call this once before any XOpenDisplay; the Go
// wrappers below also serialize access because the titlebar drag/maximize
// callbacks can arrive on different goroutines.
void ink_x11_init(void) {
    XInitThreads();
}

static int ink_ignore_x_error(Display *d, XErrorEvent *e) {
    (void)d; (void)e;
    return 0;
}

static void ink_send_message(Display *d, Window w, Atom type, long l0, long l1, long l2, long l3, long l4) {
    XEvent ev;
    memset(&ev, 0, sizeof(ev));
    ev.xclient.type = ClientMessage;
    ev.xclient.window = w;
    ev.xclient.message_type = type;
    ev.xclient.format = 32;
    ev.xclient.data.l[0] = l0;
    ev.xclient.data.l[1] = l1;
    ev.xclient.data.l[2] = l2;
    ev.xclient.data.l[3] = l3;
    ev.xclient.data.l[4] = l4;
    XSendEvent(d, DefaultRootWindow(d), False,
               SubstructureRedirectMask | SubstructureNotifyMask, &ev);
    XFlush(d);
}

static void ink_ewmh_geometry(Display *d, Window w, int x, int y, int width, int height) {
    Atom msg = XInternAtom(d, "_NET_MOVERESIZE_WINDOW", False);
    long flags = (1L << 8) | (1L << 12) | (1L << 13) | (1L << 14) | (1L << 15) | 10L;
    ink_send_message(d, w, msg, flags, x, y, width, height);
}

static int ink_supported(Display *d, const char *name) {
    Atom wanted = XInternAtom(d, name, False);
    Atom supported = XInternAtom(d, "_NET_SUPPORTED", False);
    Atom type;
    int format;
    unsigned long n, after;
    unsigned char *data = NULL;
    if (XGetWindowProperty(d, DefaultRootWindow(d), supported, 0, 4096, False,
                           XA_ATOM, &type, &format, &n, &after, &data) != Success || !data) {
        return 0;
    }
    int found = 0;
    Atom *atoms = (Atom *)data;
    for (unsigned long i = 0; i < n; i++) {
        if (atoms[i] == wanted) { found = 1; break; }
    }
    XFree(data);
    return found;
}

int ink_x11_available(void) {
    Display *d = XOpenDisplay(NULL);
    if (!d) return 0;
    XCloseDisplay(d);
    return 1;
}

int ink_strip_native_titlebar(unsigned long win) {
    if (!ink_dpy) {
        ink_dpy = XOpenDisplay(NULL);
        if (ink_dpy) XSetErrorHandler(ink_ignore_x_error);
    }
    if (!ink_dpy) return 0;
    ink_win = (Window)win;
    if (!ink_win) return 0;
    // GLFW leaves WM_CLASS at the window title unless RESOURCE_NAME is set,
    // which prevents StartupWMClass=inkbridge from matching the launcher.
    XClassHint cls;
    cls.res_name = "inkbridge";
    cls.res_class = "inkbridge";
    XSetClassHint(ink_dpy, ink_win, &cls);
    Atom motif = XInternAtom(ink_dpy, "_MOTIF_WM_HINTS", False);
    struct {
        unsigned long flags;
        unsigned long functions;
        unsigned long decorations;
        long input_mode;
        unsigned long status;
    } hints = {2, 0, 0, 0, 0};
    XChangeProperty(ink_dpy, ink_win, motif, motif, 32, PropModeReplace,
                    (unsigned char *)&hints, 5);
    XFlush(ink_dpy);
    return 1;
}

void ink_window_minimize(void) {
    if (ink_dpy && ink_win) {
        XIconifyWindow(ink_dpy, ink_win, DefaultScreen(ink_dpy));
        XFlush(ink_dpy);
    }
}

int ink_window_is_minimized(void) {
    XWindowAttributes attrs;
    if (!ink_dpy || !ink_win) return 0;
    if (!XGetWindowAttributes(ink_dpy, ink_win, &attrs)) return 0;
    return attrs.map_state == IsUnmapped;
}

int ink_window_is_visible(void) {
    XWindowAttributes attrs;
    if (!ink_dpy || !ink_win) return 0;
    if (!XGetWindowAttributes(ink_dpy, ink_win, &attrs)) return 0;
    return attrs.map_state == IsViewable;
}

void ink_window_toggle_maximize(void) {
    if (!ink_dpy || !ink_win) return;
    Atom state = XInternAtom(ink_dpy, "_NET_WM_STATE", False);
    Atom vert = XInternAtom(ink_dpy, "_NET_WM_STATE_MAXIMIZED_VERT", False);
    Atom horz = XInternAtom(ink_dpy, "_NET_WM_STATE_MAXIMIZED_HORZ", False);
    ink_send_message(ink_dpy, ink_win, state, 2, vert, horz, 1, 0);
}

void ink_window_close(void) {
    if (!ink_dpy || !ink_win) return;
    Atom protocols = XInternAtom(ink_dpy, "WM_PROTOCOLS", False);
    Atom delete = XInternAtom(ink_dpy, "WM_DELETE_WINDOW", False);
    ink_send_message(ink_dpy, ink_win, protocols, delete, CurrentTime, 0, 0, 0);
}

static void ink_pointer_root(Display *d, int *x, int *y) {
    Window root_ret, child_ret;
    int root_x = 0, root_y = 0, win_x = 0, win_y = 0;
    unsigned int mask = 0;
    XQueryPointer(d, DefaultRootWindow(d), &root_ret, &child_ret,
                  &root_x, &root_y, &win_x, &win_y, &mask);
    *x = root_x;
    *y = root_y;
}

int ink_window_start_move(void) {
    if (!ink_dpy || !ink_win) return 0;
    if (!ink_supported(ink_dpy, "_NET_WM_MOVERESIZE")) return 0;
    int x = 0, y = 0;
    ink_pointer_root(ink_dpy, &x, &y);
    Atom move = XInternAtom(ink_dpy, "_NET_WM_MOVERESIZE", False);
    ink_send_message(ink_dpy, ink_win, move, x, y, 8, 1, 1);
    return 1;
}

static int ink_drag_ptr_x, ink_drag_ptr_y;
static int ink_drag_win_x, ink_drag_win_y;

void ink_window_begin_drag(void) {
    if (!ink_dpy || !ink_win) return;
    ink_pointer_root(ink_dpy, &ink_drag_ptr_x, &ink_drag_ptr_y);
    Window child;
    if (!XTranslateCoordinates(ink_dpy, ink_win, DefaultRootWindow(ink_dpy), 0, 0,
                               &ink_drag_win_x, &ink_drag_win_y, &child)) {
        ink_drag_win_x = 0;
        ink_drag_win_y = 0;
    }
}

void ink_window_follow_pointer(void) {
    if (!ink_dpy || !ink_win) return;
    int x = 0, y = 0;
    ink_pointer_root(ink_dpy, &x, &y);
    XMoveWindow(ink_dpy, ink_win,
                ink_drag_win_x + (x - ink_drag_ptr_x),
                ink_drag_win_y + (y - ink_drag_ptr_y));
    XFlush(ink_dpy);
}

void ink_window_resize_by(int dir, int dx, int dy) {
    if (!ink_dpy || !ink_win) return;
    XWindowAttributes attrs;
    if (!XGetWindowAttributes(ink_dpy, ink_win, &attrs)) return;
    int x = 0, y = 0, w = attrs.width, h = attrs.height;
    Window child;
    XTranslateCoordinates(ink_dpy, ink_win, DefaultRootWindow(ink_dpy), 0, 0, &x, &y, &child);
    int right = x + w;
    int bottom = y + h;
    if (dir == 0 || dir == 6 || dir == 7) { x += dx; w -= dx; }
    if (dir == 2 || dir == 3 || dir == 4) { w += dx; }
    if (dir == 0 || dir == 1 || dir == 2) { y += dy; h -= dy; }
    if (dir == 4 || dir == 5 || dir == 6) { h += dy; }
    // When a left/top drag clamps at the minimum, keep the opposite edge
    // anchored instead of letting x/y keep following the pointer (which slid
    // the whole window across the screen at minimum size).
    if (w < 480) {
        w = 480;
        if (dir == 0 || dir == 6 || dir == 7) x = right - w;
    }
    if (h < 360) {
        h = 360;
        if (dir == 0 || dir == 1 || dir == 2) y = bottom - h;
    }
    XMoveResizeWindow(ink_dpy, ink_win, x, y, w, h);
    XFlush(ink_dpy);
}

void ink_window_start_resize(int dir) {
    if (!ink_dpy || !ink_win) return;
    if (!ink_supported(ink_dpy, "_NET_WM_MOVERESIZE")) return;
    int x = 0, y = 0;
    ink_pointer_root(ink_dpy, &x, &y);
    Atom move = XInternAtom(ink_dpy, "_NET_WM_MOVERESIZE", False);
    ink_send_message(ink_dpy, ink_win, move, x, y, dir, 1, 1);
}

int ink_window_is_maximized(void) {
    if (!ink_dpy || !ink_win) return 0;
    Atom state = XInternAtom(ink_dpy, "_NET_WM_STATE", False);
    Atom vert = XInternAtom(ink_dpy, "_NET_WM_STATE_MAXIMIZED_VERT", False);
    Atom horz = XInternAtom(ink_dpy, "_NET_WM_STATE_MAXIMIZED_HORZ", False);
    Atom type;
    int format;
    unsigned long n, after;
    unsigned char *data = NULL;
    if (XGetWindowProperty(ink_dpy, ink_win, state, 0, 1024, False, XA_ATOM,
                           &type, &format, &n, &after, &data) != Success || !data) {
        return 0;
    }
    int found = 0;
    Atom *atoms = (Atom *)data;
    for (unsigned long i = 0; i < n; i++) {
        if (atoms[i] == vert || atoms[i] == horz) {
            found = 1;
            break;
        }
    }
    XFree(data);
    return found;
}
*/
import "C"

import (
	"math"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
)

var x11Mu sync.Mutex

func init() {
	// XInitThreads must run before the first Xlib call. Fyne starts GLFW on
	// the main thread, while titlebar callbacks may arrive from goroutines.
	C.ink_x11_init()
}

func withX11(fn func()) {
	x11Mu.Lock()
	defer x11Mu.Unlock()
	fn()
}

func x11Available() bool {
	var ok bool
	withX11(func() { ok = C.ink_x11_available() != 0 })
	return ok
}

func stripNativeTitlebar(handle uintptr) bool {
	var ok bool
	withX11(func() { ok = C.ink_strip_native_titlebar(C.ulong(handle)) != 0 })
	return ok
}

func stripNativeTitlebarContext(ctx any) bool {
	x11, ok := ctx.(driver.X11WindowContext)
	if !ok || x11.WindowHandle == 0 {
		return false
	}
	return stripNativeTitlebar(x11.WindowHandle)
}

func applyWindowsTitleBar(string, bool) {}

func windowMinimize()               { withX11(func() { C.ink_window_minimize() }) }
func windowMinimizeSupported() bool { return x11Available() }
func windowToggleMaximize()         { withX11(func() { C.ink_window_toggle_maximize() }) }
func windowClose()                  { withX11(func() { C.ink_window_close() }) }
func windowStartMove() bool {
	var ok bool
	withX11(func() { ok = C.ink_window_start_move() != 0 })
	return ok
}
func windowBeginDrag()     { withX11(func() { C.ink_window_begin_drag() }) }
func windowFollowPointer() { withX11(func() { C.ink_window_follow_pointer() }) }
func windowStartResize(dir int) {
	withX11(func() { C.ink_window_start_resize(C.int(dir)) })
}
func windowResizeBy(dir, dx, dy int) {
	// Fyne drag deltas are logical pixels; XMoveResizeWindow works in physical
	// pixels. Without the scale factor a HiDPI edge drag moved the frame at
	// half the pointer speed (Windows already scales in its implementation).
	// Use the float setting so fractional 1.25/1.5 scales stay aligned too.
	scale := 1.0
	if app := fyne.CurrentApp(); app != nil && app.Settings() != nil {
		if s := app.Settings().Scale(); s > 0 {
			scale = float64(s)
		}
	}
	dx = int(math.Round(float64(dx) * scale))
	dy = int(math.Round(float64(dy) * scale))
	withX11(func() { C.ink_window_resize_by(C.int(dir), C.int(dx), C.int(dy)) })
}
func windowIsMaximized() bool {
	var ok bool
	withX11(func() { ok = C.ink_window_is_maximized() != 0 })
	return ok
}

func windowIsMinimized() bool {
	var ok bool
	withX11(func() { ok = C.ink_window_is_minimized() != 0 })
	return ok
}

func windowIsVisible() bool {
	var ok bool
	withX11(func() { ok = C.ink_window_is_visible() != 0 })
	return ok
}

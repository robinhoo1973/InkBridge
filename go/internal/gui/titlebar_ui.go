package gui

import (
	"fmt"
	"image/color"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/version"
)

// prepareLinuxTitlebar forces X11 when possible. Fyne's GLFW backend chooses
// Wayland at process start and gives no public undecorated-window switch; on
// native Wayland we keep the native titlebar rather than show dead controls.
func prepareLinuxTitlebar() {
	if runtime.GOOS != "linux" || titlebarMode() == "native" {
		return
	}
	if os.Getenv("DISPLAY") == "" || !x11Available() {
		return
	}
	// WSLg and most desktops provide XWayland. Fyne's documented escape hatch
	// forces GLFW onto X11 so the client-side titlebar has a real XID.
	_ = os.Setenv("FYNE_PLATFORM", "x11")
}

func titlebarMode() string {
	if os.Getenv("INKBRIDGE_NATIVE_TITLEBAR") == "1" {
		return "native"
	}
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("INKBRIDGE_TITLEBAR")))
	if mode == "native" || mode == "custom" {
		return mode
	}
	return "auto"
}

func (u *ui) buildCustomTitlebar() fyne.CanvasObject {
	u.customLogin = newChip("weread", "微信读书 未登录", hex("#6b7280"), nil)
	u.customLogin.Reserve("微信读书 未登录")
	u.customKindle = newChip("kindledevice", "Kindle USB 未连接", hex("#6b7280"), nil)
	u.customKindle.Reserve("Kindle 挂载失败")
	u.customCloud = newChip("kindlecloud", "Kindle 云端 未授权", hex("#38bdf8"), nil)
	u.customCloud.Reserve("Kindle 云端 未选择设备")

	icon := canvas.NewImageFromResource(appIcon())
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(20, 20))
	// Keep the version visible on X11, where this client-side titlebar replaces
	// the native window title (which carries the version on other platforms).
	title := widget.NewLabelWithStyle("Kindle × 微信读书 同步工具  v"+version.String(), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	left := container.NewHBox(icon, title)

	u.minBtn = widget.NewButtonWithIcon("", theme.WindowMinimizeIcon(), u.minimizeWindow)
	u.minBtn.Importance = widget.LowImportance
	minBtn := container.NewGridWrap(fyne.NewSize(titleControlWidth, titlebarHeight), u.minBtn)
	u.maxBtn = widget.NewButtonWithIcon("", theme.WindowMaximizeIcon(), u.toggleMaximize)
	u.maxBtn.Importance = widget.LowImportance
	maxBtn := container.NewGridWrap(fyne.NewSize(titleControlWidth, titlebarHeight), u.maxBtn)
	u.closeBtn = widget.NewButtonWithIcon("", theme.WindowCloseIcon(), u.requestClose)
	u.closeBtn.Importance = widget.LowImportance
	closeBtn := container.NewGridWrap(fyne.NewSize(titleControlWidth, titlebarHeight), u.closeBtn)
	u.customAvatar = newAvatarButton(u.showAccountMenu)
	right := container.NewHBox(u.customLogin, u.customCloud, u.customKindle, minBtn, maxBtn, closeBtn)

	drag := newTitleDragSurface(u)
	// The title text is not interactive, so put a transparent drag surface on
	// top of it: double-clicking the title must zoom just like the empty
	// center of the bar. Keep the controls in the Border's right slot so their
	// tap hit-testing is not covered by this surface.
	leftDrag := newTitleDragSurface(u)
	leftBox := container.NewStack(left, leftDrag)
	content := container.NewBorder(nil, nil, leftBox, right, drag)
	u.customBarBg = canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	bar := container.NewStack(u.customBarBg, content)
	bar.Resize(fyne.NewSize(0, titlebarHeight))
	return bar
}

func (u *ui) toggleMaximize() {
	windowToggleMaximize()
	// Reflect the new state immediately; on macOS the native zoom may still be
	// settling, so re-check once after the animation window.
	u.maximized = windowIsMaximized()
	u.updateMaximizeIcon()
	time.AfterFunc(180*time.Millisecond, func() {
		if u.isClosed() {
			return
		}
		fyne.Do(func() {
			if u.isClosed() {
				return
			}
			// windowIsMaximized touches native window state. On macOS that
			// state is owned by the main thread, so read it inside fyne.Do.
			max := windowIsMaximized()
			if u.maximized == max {
				return
			}
			u.maximized = max
			u.updateMaximizeIcon()
		})
	})
}

func (u *ui) updateMaximizeIcon() {
	if u.maxBtn == nil {
		return
	}
	icon := theme.WindowMaximizeIcon()
	if u.maximized {
		icon = restoreIcon(u.dark)
	}
	u.maxBtn.SetIcon(icon)
}

func (u *ui) tryCustomTitlebar() {
	if titlebarMode() == "native" {
		return
	}
	nw, ok := u.win.(driver.NativeWindow)
	if !ok {
		return
	}
	nw.RunNative(func(ctx any) {
		if !stripNativeTitlebarContext(ctx) {
			return
		}
		installNativeDoubleClick(u.toggleMaximize)
		go func() {
			fyne.Do(func() {
				u.titleHost.Objects = []fyne.CanvasObject{u.customTitle}
				u.titleHost.Refresh()
				// The detail sheet owns the workspace while open; do not put
				// resize grips back on top of it.
				if u.detail == nil || !u.detail.visible {
					u.resizeOverlay.Show()
					u.resizeOverlay.Refresh()
				}
				u.maximized = windowIsMaximized()
				u.updateMaximizeIcon()
				u.applyTheme()
			})
		}()
	})
}

func (u *ui) requestClose() {
	u.handleClose()
}

// titleDragSurface fills the non-interactive part of the custom titlebar.
var nativeTitlebarDoubleClick atomic.Bool

func doubleTapWindow() time.Duration {
	if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
		if d := app.Driver().DoubleTapDelay(); d > 0 {
			return d
		}
	}
	return 500 * time.Millisecond
}

type titleDragSurface struct {
	widget.BaseWidget
	ui         *ui
	dragUntil  atomic.Int64
	movedUntil atomic.Int64
	lastClick  atomic.Int64
	lastX      atomic.Int32
	lastY      atomic.Int32
	doubleAt   atomic.Int64
	manual     bool
}

func newTitleDragSurface(u *ui) *titleDragSurface {
	d := &titleDragSurface{ui: u}
	d.ExtendBaseWidget(d)
	return d
}

func (d *titleDragSurface) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

const (
	titlebarHeight    = 40
	titleControlWidth = 46

	// titlebarRightClusterWidth covers the three 40px status chips, the three
	// 46px caption controls, the five 4px HBox gaps and the Border gutter that
	// separates the drag surface from that HBox. Native double-click handling
	// must not maximize when a click lands on a chip or caption button.
	titlebarRightClusterWidth = 3*chipHit + 3*titleControlWidth + 5*4 + 4

	titleDragRestartWindow = 400 * time.Millisecond
	titleDragMovedWindow   = 250 * time.Millisecond
)

// MouseDown implements desktop.Mouseable. Fyne's DoubleTapped is not always
// delivered when a drag surface also handles Dragged, so count clicks here as
// well; the second press within the system double-click interval zooms.
func (d *titleDragSurface) MouseDown(e *desktop.MouseEvent) {
	if nativeTitlebarDoubleClick.Load() || e == nil || e.Button != desktop.MouseButtonPrimary {
		return
	}
	now := time.Now().UnixNano()
	// A click at the end of a drag is not a titlebar double-click. Reset the
	// sequence instead of comparing it with a press from before the drag.
	if d.dragUntil.Load() > now || d.movedUntil.Load() > now {
		d.lastClick.Store(0)
		return
	}
	x := int32(e.Position.X)
	y := int32(e.Position.Y)
	last := d.lastClick.Load()
	near := absInt32(x-d.lastX.Load()) <= 8 && absInt32(y-d.lastY.Load()) <= 8
	if last != 0 && near && now-last <= int64(doubleTapWindow()) {
		d.lastClick.Store(0)
		d.doubleAt.Store(now)
		if d.ui != nil {
			d.ui.toggleMaximize()
		}
		return
	}
	d.lastClick.Store(now)
	d.lastX.Store(x)
	d.lastY.Store(y)
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (d *titleDragSurface) MouseUp(*desktop.MouseEvent) {}

func (d *titleDragSurface) DoubleTapped(*fyne.PointEvent) {
	// MouseDown normally wins the race on Windows. Keep this path for macOS
	// builds where Fyne only reports DoubleTapped, but do not toggle twice.
	if d.ui == nil || nativeTitlebarDoubleClick.Load() {
		return
	}
	now := time.Now().UnixNano()
	if d.dragUntil.Load() > now || d.movedUntil.Load() > now {
		return
	}
	if now-d.doubleAt.Load() < int64(doubleTapWindow()) {
		return
	}
	d.ui.toggleMaximize()
}

func (d *titleDragSurface) Dragged(e *fyne.DragEvent) {
	now := time.Now().UnixNano()
	d.movedUntil.Store(now + int64(titleDragMovedWindow))
	if d.dragUntil.Load() <= now {
		d.dragUntil.Store(now + int64(titleDragRestartWindow))
		// EWMH moveresize is the native path. WSLg/XWayland window managers
		// can interpret it badly, so use direct XMoveWindow there. Ignore the
		// first delta: Fyne reports the pointer's jump into the drag surface.
		// Follow the absolute pointer position instead of accumulating Fyne
		// deltas; this removes the visible lag on XWayland/WSLg. Follow once
		// immediately so the window does not wait for the next drag frame.
		windowBeginDrag()
		windowFollowPointer()
		return
	}
	windowFollowPointer()
}

func (d *titleDragSurface) DragEnd() {
	d.dragUntil.Store(0)
	d.movedUntil.Store(time.Now().UnixNano() + int64(titleDragMovedWindow))
}

// resizeSurface restores a resize affordance after server decorations are
// removed. It is harmless on native windows because the X11 handle is unset.
type resizeSurface struct {
	widget.BaseWidget
	ui        *ui
	dir       int
	dragUntil atomic.Int64
}

func newResizeSurface(u *ui, dir int) *resizeSurface {
	r := &resizeSurface{ui: u, dir: dir}
	r.ExtendBaseWidget(r)
	return r
}

func (r *resizeSurface) Dragged(e *fyne.DragEvent) {
	now := time.Now().UnixNano()
	if r.dragUntil.Load() <= now {
		r.dragUntil.Store(now + int64(400*time.Millisecond))
		return
	}
	windowResizeBy(r.dir, int(e.Dragged.DX), int(e.Dragged.DY))
}

func (r *resizeSurface) DragEnd() { r.dragUntil.Store(0) }

func restoreIcon(dark bool) fyne.Resource {
	stroke := "#e5e7eb"
	if !dark {
		stroke = "#1f2937"
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path fill="none" stroke="%s" stroke-width="1.2" d="M5 3h7v7H5zM3 6h2v6h6v2H3z"/></svg>`, stroke)
	return fyne.NewStaticResource("windowRestore-"+stroke, []byte(svg))
}

// newResizeOverlay adds invisible 6px edge/corner grips after the native
// decorations are removed. The center is empty, so normal clicks fall through.
func newResizeOverlay(u *ui) *fyne.Container {
	surfaces := make([]fyne.CanvasObject, 8)
	for i := range surfaces {
		surfaces[i] = newResizeSurface(u, i)
	}
	return container.New(&resizeOverlayLayout{}, surfaces...)
}

type resizeOverlayLayout struct{}

func (l *resizeOverlayLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(1, 1)
}

func (l *resizeOverlayLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	const edge = 6
	if len(objects) != 8 || size.Width <= edge*2 || size.Height <= edge*2 {
		for _, o := range objects {
			o.Hide()
		}
		return
	}
	w, h := size.Width, size.Height
	positions := []fyne.Position{
		fyne.NewPos(0, 0),
		fyne.NewPos(edge, 0),
		fyne.NewPos(w-edge, 0),
		fyne.NewPos(w-edge, edge),
		fyne.NewPos(w-edge, h-edge),
		fyne.NewPos(edge, h-edge),
		fyne.NewPos(0, h-edge),
		fyne.NewPos(0, edge),
	}
	sizes := []fyne.Size{
		fyne.NewSize(edge, edge),
		fyne.NewSize(w-2*edge, edge),
		fyne.NewSize(edge, edge),
		fyne.NewSize(edge, h-2*edge),
		fyne.NewSize(edge, edge),
		fyne.NewSize(w-2*edge, edge),
		fyne.NewSize(edge, edge),
		fyne.NewSize(edge, h-2*edge),
	}
	for i, o := range objects {
		o.Show()
		o.Move(positions[i])
		o.Resize(sizes[i])
		o.Refresh()
	}
}

func (r *resizeSurface) CreateRenderer() fyne.WidgetRenderer {
	rect := canvas.NewRectangle(color.Transparent)
	rect.SetMinSize(fyne.NewSize(24, 24))
	if r.dir == 4 && r.ui != nil {
		glyph := canvas.NewText("◢", theme.Color(theme.ColorNameDisabled))
		glyph.TextSize = 12
		glyph.Alignment = fyne.TextAlignCenter
		return widget.NewSimpleRenderer(container.NewStack(rect, container.NewCenter(glyph)))
	}
	return widget.NewSimpleRenderer(rect)
}

func (r *resizeSurface) Cursor() desktop.Cursor {
	switch r.dir {
	case 0, 4:
		return desktop.NWSEResizeCursor
	case 1, 5:
		return desktop.VResizeCursor
	case 2, 6:
		return desktop.NESWResizeCursor
	default:
		return desktop.HResizeCursor
	}
}

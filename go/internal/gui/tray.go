package gui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/version"
)

// setupTray installs the system-tray icon and the small settings menu. The
// menu deliberately keeps expert switches (root/state/settings paths, titlebar
// mode, TLS overrides) on the environment surface: they are needed rarely and are
// dangerous to flip while a job is running. Only everyday actions live here.
func (u *ui) setupTray() {
	if os.Getenv("INKBRIDGE_NO_TRAY") == "1" {
		return
	}
	// Do not even call SetSystemTrayMenu when there is no host. Fyne's systray
	// initializes a hidden GLFW window; on a headless Xvfb it can fail before
	// ShowAndRun and take the whole app down. No host also means close=quit.
	if !trayHostReady() {
		return
	}
	app, ok := u.app.(desktop.App)
	if !ok {
		return
	}
	// Fyne initialises the tray item in SetSystemTrayMenu; setting the icon
	// first can leave macOS without a status item. Menu first, icon second.
	menu := u.trayMenu()
	app.SetSystemTrayMenu(menu)
	if icon := trayIcon(); icon != nil {
		app.SetSystemTrayIcon(icon)
	}
	app.SetSystemTrayWindow(u.win)
	u.trayReady = true
}

// refreshTrayMenu re-registers the whole tray menu. Fyne cannot refresh a
// ChildMenu in place, so rebuilding the root menu is the only way to repaint a
// submenu checkbox.
func (u *ui) refreshTrayMenu() {
	if !u.trayReady {
		return
	}
	app, ok := u.app.(desktop.App)
	if !ok {
		return
	}
	// Rebuilding while the tray menu is still tracking can leave macOS with a
	// detached menu whose items no longer receive clicks. Let the current menu
	// close first, then replace it on the Fyne goroutine.
	time.AfterFunc(250*time.Millisecond, func() {
		if u.isClosed() {
			return
		}
		fyne.Do(func() {
			// Check closed inside the Fyne callback too: shutdown may have
			// started between the timer firing and the queued callback running,
			// and Fyne drains queued callbacks after the systray loop stops.
			if u.isClosed() {
				return
			}
			app.SetSystemTrayMenu(u.trayMenu())
		})
	})
}

func trayHostReady() bool {
	if runtime.GOOS == "darwin" {
		// Fyne's macOS status item is only reliable from an app bundle. A raw
		// tarball binary must not hide its only window into an invisible tray.
		exe, err := os.Executable()
		if err != nil || !strings.Contains(exe, ".app/Contents/MacOS/") {
			return os.Getenv("INKBRIDGE_ALLOW_UNBUNDLED_TRAY") == "1"
		}
		return true
	}
	if runtime.GOOS != "linux" {
		return true
	}
	// No desktop session means there is nowhere for a tray icon to live.
	if os.Getenv("XDG_CURRENT_DESKTOP") == "" && os.Getenv("DESKTOP_SESSION") == "" {
		return false
	}
	// Fyne does not expose systray registration errors. Ask D-Bus for the
	// StatusNotifierWatcher that its Linux backend registers with. Missing
	// tooling or a timeout is treated as "no tray": hiding the only window
	// with no way to restore it is worse than closing the app.
	path, err := exec.LookPath("dbus-send")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path,
		"--session",
		"--dest=org.freedesktop.DBus",
		"--type=method_call",
		"--print-reply",
		"/org/freedesktop/DBus",
		"org.freedesktop.DBus.NameHasOwner",
		"string:org.kde.StatusNotifierWatcher",
	).Output()
	return err == nil && bytes.Contains(out, []byte("boolean true"))
}

func (u *ui) trayMenu() *fyne.Menu {
	settings := fyne.NewMenu("应用设置")
	// Use the native icon column instead of text glyphs. Each glyph had a
	// different width, so the labels did not share a left edge; MenuItem icons
	// are laid out by the host in one column with the labels aligned.
	themeItem := fyne.NewMenuItemWithIcon("切换主题", theme.ColorPaletteIcon(), u.toggleTheme)
	soundItem := u.newConnectSoundItem(settings)
	soundItem.Icon = theme.VolumeUpIcon()
	// fyne.Menu.Refresh only re-registers the top-level tray menu, so the
	// child-menu checkbox never repaints from the existing action. Rebuild the
	// root menu so the saved preference is reflected immediately.
	toggleSound := soundItem.Action
	soundItem.Action = func() {
		if toggleSound != nil {
			toggleSound()
		}
		u.refreshTrayMenu()
	}
	autostartItem := fyne.NewMenuItemWithIcon("开机自启动", theme.HomeIcon(), u.toggleAutostart)
	autostartItem.Checked = autostartEnabled()
	dirItem := fyne.NewMenuItemWithIcon("状态目录", theme.FolderIcon(), u.openStateDir)
	// Dialogs are canvas overlays of u.win: if the window is hidden in the
	// tray, showing one is invisible. Reveal the window first.
	cloudItem := fyne.NewMenuItemWithIcon("Kindle 云端", theme.ComputerIcon(), func() { u.showWindow(); u.showCloudSettings() })
	settings.Items = []*fyne.MenuItem{themeItem, soundItem, autostartItem, cloudItem, dirItem}

	settingsItem := fyne.NewMenuItemWithIcon("应用设置", theme.SettingsIcon(), nil)
	settingsItem.ChildMenu = settings
	showItem := fyne.NewMenuItemWithIcon("显示窗口", theme.VisibilityIcon(), u.showWindow)
	guideItem := fyne.NewMenuItemWithIcon("使用引导", theme.HelpIcon(), func() {
		fyne.Do(func() { u.startGuide(true) })
	})
	aboutItem := fyne.NewMenuItemWithIcon("关于应用", theme.InfoIcon(), u.showAbout)
	quit := fyne.NewMenuItemWithIcon("退出应用", theme.LogoutIcon(), u.requestQuit)
	// Fyne appends its own localized "Quit" unless the last item is marked
	// IsQuit. Mark ours so the tray shows exactly one exit action, and keep
	// our shutdown hook instead of the driver's bare Quit.
	quit.IsQuit = true
	return fyne.NewMenu("InkBridge",
		showItem,
		guideItem,
		settingsItem,
		fyne.NewMenuItemSeparator(),
		aboutItem,
		quit,
	)
}

// handleClose is the window-manager close action. With a tray available the
// window is hidden so downloads, USB polling and login keep running; only the
// tray "退出" item shuts the app down.
func (u *ui) handleClose() {
	if u.trayReady && !u.quitting.Load() {
		u.windowHidden.Store(true)
		u.win.Hide()
		return
	}
	// Without a tray there is no way to restore a hidden window. Minimizing
	// would strand the process behind a taskbar entry that looks like a
	// close, so close quits outright.
	u.requestQuit()
}

// minimizeWindow records that the tray must call Show to restore the window.
// Without this, Show on a minimized window is skipped as "already visible"
// and the tray's 显示窗口 item appears dead.
func (u *ui) minimizeWindow() {
	if !windowMinimizeSupported() {
		return
	}
	u.windowHidden.Store(true)
	windowMinimize()
}

func (u *ui) showWindow() {
	// Fyne's Show on an already-visible window re-applies the window
	// position. With a maximized custom-titlebar window that moves the frame
	// above the screen and clips the titlebar. Only call Show when hidden.
	// Check the real window state first: Fyne's tray-icon click calls Show
	// directly without touching windowHidden, so a stale flag must not force a
	// second Show on an already-visible (possibly maximized) window. A wrapper
	// around fyne.Window is not an option because SetSystemTrayWindow
	// type-asserts the concrete glfw window.
	u.windowHidden.Store(false)
	if !windowIsMinimized() && windowIsVisible() && u.win.Content() != nil {
		u.win.RequestFocus()
		return
	}
	u.win.Show()
	// Hiding and re-showing can drop the maximized state on some window
	// managers. Restore it without toggling a window that is still maximized.
	if u.maximized && !windowIsMaximized() {
		windowToggleMaximize()
	}
	// Fyne's Show is queued on the driver thread. Check once more after it has
	// actually re-shown the window; a SetPos from doShowAgain can drop zoom.
	if u.maximized {
		time.AfterFunc(150*time.Millisecond, func() {
			fyne.Do(func() {
				if u.isClosed() || !u.maximized {
					return
				}
				if !windowIsMaximized() {
					windowToggleMaximize()
					u.maximized = windowIsMaximized()
					u.updateMaximizeIcon()
				}
			})
		})
	}
	u.win.RequestFocus()
}

// toggleAutostart flips the OS login item and reflects the real state back in
// the tray menu. A failed write must leave the checkbox unchanged.
func (u *ui) toggleAutostart() {
	enable := !autostartEnabled()
	if err := setAutostart(enable); err != nil {
		u.showWindow()
		showErrorDialog(fmt.Errorf("设置开机自启动失败：%w", err), u.win)
		return
	}
	if enable {
		u.notify("开机自启动", "InkBridge 将在下次登录时自动启动。")
	} else {
		u.notify("开机自启动", "InkBridge 将不再随系统登录启动。")
	}
	u.refreshTrayMenu()
}

func (u *ui) requestQuit() {
	if !u.quitting.CompareAndSwap(false, true) {
		return
	}
	u.shutdownOnce.Do(u.shutdown)
	u.win.Close()
	u.app.Quit()
}

func (u *ui) showAbout() {
	// Use a standalone window instead of a canvas overlay: About can be
	// opened from the tray while the main window is hidden, and it must not
	// reveal the main window just to host the dialog.
	win := u.app.NewWindow("关于 InkBridge")
	win.SetIcon(windowIcon())

	icon := canvas.NewImageFromResource(appIcon())
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(56, 56))
	iconBox := container.NewGridWrap(fyne.NewSize(56, 56), icon)

	title := widget.NewLabelWithStyle("InkBridge", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameHeadingText
	subtitle := widget.NewLabel("Kindle × 微信读书 同步工具")
	subtitle.Importance = widget.LowImportance

	build := version.Build
	if build == "" || build == "0" {
		build = "—"
	}
	info := widget.NewLabel(fmt.Sprintf(
		"版本：%s\nBuild：%s\n平台：%s/%s\n状态目录：%s",
		version.String(), build, runtime.GOOS, runtime.GOARCH, u.svc.Paths.StateDir))
	info.Wrapping = fyne.TextWrapWord
	info.SizeName = theme.SizeNameCaptionText

	closeBtn := widget.NewButtonWithIcon("关闭", theme.CancelIcon(), func() { win.Close() })
	body := container.NewBorder(nil, closeBtn, nil, nil,
		container.NewVBox(
			container.NewBorder(nil, nil, iconBox, nil,
				vCenter(container.NewVBox(title, subtitle))),
			widget.NewSeparator(),
			info,
		))
	win.SetContent(container.NewPadded(body))
	win.Resize(fyne.NewSize(440, 300))
	win.CenterOnScreen()
	win.Show()
}

func (u *ui) openStateDir() {
	dir := u.svc.Paths.StateDir
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		showErrorDialog(fmt.Errorf("打开状态目录失败：%w", err), u.win)
	}
}

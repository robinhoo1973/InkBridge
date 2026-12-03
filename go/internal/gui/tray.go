package gui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/robinhoo1973/InkBridge/go/internal/version"
)

// setupTray installs the system-tray icon and the small settings menu. The
// menu deliberately keeps expert switches (root/state/settings paths, titlebar
// mode, TLS overrides) on the CLI/env surface: they are needed rarely and are
// dangerous to flip while a job is running. Only everyday actions live here.
func (u *ui) setupTray() {
	if os.Getenv("INKBRIDGE_NO_TRAY") == "1" {
		return
	}
	app, ok := u.app.(desktop.App)
	if !ok {
		return
	}
	if icon := appIcon(); icon != nil {
		app.SetSystemTrayIcon(icon)
	}
	quit := fyne.NewMenuItem("退出", u.requestQuit)
	// Fyne appends its own localized "Quit" unless the last item is marked
	// IsQuit. Mark ours so the tray shows exactly one exit action, and keep
	// our shutdown hook instead of the driver's bare Quit.
	quit.IsQuit = true
	menu := fyne.NewMenu("InkBridge",
		fyne.NewMenuItem("显示主窗口", u.showWindow),
		fyne.NewMenuItem("切换深色/浅色主题", u.toggleTheme),
		fyne.NewMenuItem("打开状态目录", u.openStateDir),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("关于 InkBridge v"+version.String(), u.showAbout),
		quit,
	)
	soundItem := u.newConnectSoundItem(menu)
	menu.Items = append(menu.Items[:len(menu.Items)-1],
		append([]*fyne.MenuItem{soundItem}, menu.Items[len(menu.Items)-1:]...)...)
	app.SetSystemTrayMenu(menu)
	app.SetSystemTrayWindow(u.win)
	u.trayReady = true
}

// handleClose is the window-manager close action. With a tray available the
// window is hidden so downloads, USB polling and login keep running; only the
// tray "退出" item shuts the app down.
func (u *ui) handleClose() {
	if u.trayReady && !u.quitting.Load() {
		u.win.Hide()
		return
	}
	u.requestQuit()
}

func (u *ui) showWindow() {
	u.win.Show()
	u.win.RequestFocus()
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
	dialog.ShowInformation("关于 InkBridge",
		fmt.Sprintf("版本：%s\n平台：%s/%s\n状态目录：%s", version.String(), runtime.GOOS, runtime.GOARCH, u.svc.Paths.StateDir),
		u.win)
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
		dialog.ShowError(fmt.Errorf("打开状态目录失败：%w", err), u.win)
	}
}

package gui

import (
	"os/exec"
	"runtime"

	"fyne.io/fyne/v2"
)

// sendDesktopNotification uses notify-send on Linux when available. Fyne's
// XDG backend passes expire_timeout=0 to the notification daemon, which means
// "never expire" under the freedesktop spec, so completion messages stayed on
// screen. notify-send lets InkBridge request a short timeout and replace its
// own previous toast.
func sendDesktopNotification(app fyne.App, title, message string) {
	if runtime.GOOS == "linux" {
		if path, err := exec.LookPath("notify-send"); err == nil {
			cmd := exec.Command(path,
				"--app-name=InkBridge",
				"--expire-time=3000",
				"--hint=string:x-canonical-private-synchronous:inkbridge",
				"--", title, message)
			if err := cmd.Start(); err == nil {
				go func() { _ = cmd.Wait() }()
				return
			}
		}
	}
	app.SendNotification(fyne.NewNotification(title, message))
}

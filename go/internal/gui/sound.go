package gui

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"time"

	"fyne.io/fyne/v2"
)

const (
	connectSoundPreference = "sound.connect"
	connectSoundCooldown   = 10 * time.Second
)

func (u *ui) soundEnabled() bool {
	if os.Getenv("INKBRIDGE_QUIET") == "1" {
		return false
	}
	return u.app.Preferences().BoolWithFallback(connectSoundPreference, false)
}

// noteConnection rings only on a real false→true transition. The first
// observation is a baseline, so starting with an already-connected Kindle or
// an already-valid session is silent; replugging or logging in later is not.
func (u *ui) noteConnection(kind string, connected bool) {
	u.connMu.Lock()
	known, was := &u.loginKnown, &u.loginConnected
	if kind == "device" {
		known, was = &u.deviceKnown, &u.deviceConnected
	}
	first := !*known
	*known = true
	rose := *was == false && connected
	*was = connected
	chime := !first && rose
	if chime {
		if time.Since(u.lastConnectChime) < connectSoundCooldown {
			chime = false
		} else {
			u.lastConnectChime = time.Now()
		}
	}
	u.connMu.Unlock()
	if chime && u.soundEnabled() {
		go playConnectSound()
	}
}

// playConnectSound is best-effort, bounded to two seconds, and never blocks
// the UI or reports errors. It intentionally calls fixed OS helpers instead
// of pulling in an audio stack.
func playConnectSound() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive",
			"-Command", "[System.Media.SystemSounds]::Asterisk.Play()")
	case "darwin":
		cmd = exec.CommandContext(ctx, "afplay", "/System/Library/Sounds/Glass.aiff")
	default:
		if _, err := exec.LookPath("canberra-gtk-play"); err == nil {
			cmd = exec.CommandContext(ctx, "canberra-gtk-play", "-i", "complete")
		} else if _, err := exec.LookPath("paplay"); err == nil {
			sound := "/usr/share/sounds/freedesktop/stereo/complete.oga"
			if _, err := os.Stat(sound); err == nil {
				cmd = exec.CommandContext(ctx, "paplay", sound)
			}
		}
	}
	if cmd != nil {
		_ = hideConsole(cmd).Run()
	}
}

// newConnectSoundItem builds the tray checkbox. The preference is opt-in:
// connection success is already shown visually and a default beep is
// disruptive in shared/recorded environments.
func (u *ui) newConnectSoundItem(menu *fyne.Menu) *fyne.MenuItem {
	item := fyne.NewMenuItem("连接成功提示音", nil)
	item.Checked = u.soundEnabled()
	item.Action = func() {
		item.Checked = !item.Checked
		u.app.Preferences().SetBool(connectSoundPreference, item.Checked)
		if menu != nil {
			menu.Refresh()
		}
	}
	return item
}

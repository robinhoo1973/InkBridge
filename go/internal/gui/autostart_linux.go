//go:build linux

package gui

import (
	"os"
	"path/filepath"
	"strings"
)

const autostartDesktopName = "inkbridge.desktop"

func autostartFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", autostartDesktopName), nil
}

func autostartEnabled() bool {
	path, err := autostartFile()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	hidden := false
	enabled := false
	for _, line := range strings.Split(string(data), "\n") {
		switch strings.TrimSpace(line) {
		case "Hidden=true":
			hidden = true
		case "X-GNOME-Autostart-enabled=true":
			enabled = true
		}
	}
	return !hidden && enabled
}

func setAutostart(enabled bool) error {
	path, err := autostartFile()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := autostartExecutable()
	if err != nil {
		return err
	}
	content := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=InkBridge\n" +
		"Comment=Kindle × 微信读书 同步工具\n" +
		"Exec=" + desktopExecQuote(exe) + "\n" +
		"Terminal=false\n" +
		"StartupNotify=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	return writeAutostartFile(path, content)
}

// desktopExecQuote follows the Desktop Entry specification for quoting one
// Exec argument. There are two escape layers: quoted-argument escaping first,
// then general string escaping. A literal backslash therefore becomes four
// backslashes in the file, as the spec requires.
func desktopExecQuote(s string) string {
	quoted := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"`", "\\`",
		`$`, `\$`,
		`%`, `%%`,
	).Replace(s)
	escaped := strings.NewReplacer(
		`\`, `\\`,
		"\n", `\n`,
		"\r", `\r`,
		"\t", `\t`,
	).Replace(quoted)
	return `"` + escaped + `"`
}

// Package legacy removes program files created by the retired Python
// installation. External tools (Calibre, Node, weread-omni) are still used by
// the Go implementation and are deliberately left untouched.
package legacy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Cleanup removes Python-era InkBridge program files for the current user.
// State, Kindle caches and external tools are preserved.
func Cleanup() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return cleanupHome(home)
}

func cleanupHome(home string) []string {
	var removed []string
	remove := func(path string) {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return
		}
		if os.Remove(path) == nil {
			removed = append(removed, path)
		}
	}
	var appDir string
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(home, "AppData", "Local")
		}
		appDir = filepath.Join(base, "Programs", "InkBridge")
	default:
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" {
			base = filepath.Join(home, ".local", "share")
		}
		appDir = filepath.Join(base, "InkBridge")
	}
	for _, name := range []string{
		"inkbridge.py", "inkbridge.sh", "inkbridge.cmd",
		"kws.py", "kws.sh", "kws.cmd",
	} {
		remove(filepath.Join(appDir, name))
	}

	// Shell launchers written by the Python installer. Only remove wrappers
	// that point at the Python launcher; never remove an unrelated binary.
	for _, dir := range []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, "bin"),
	} {
		for _, name := range []string{"inkbridge", "kws"} {
			path := filepath.Join(dir, name)
			data, err := os.ReadFile(path)
			if err != nil || len(data) > 4096 {
				continue
			}
			text := string(data)
			if strings.Contains(text, "InkBridge/inkbridge.sh") ||
				strings.Contains(text, "kindle-weread-sync/inkbridge.sh") ||
				strings.Contains(text, "InkBridge/kws.sh") ||
				strings.Contains(text, "kindle-weread-sync/kws.sh") {
				remove(path)
			}
		}
	}
	return removed
}

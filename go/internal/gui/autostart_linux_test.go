//go:build linux

package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutostartLinuxToggleWritesXDGEntry(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	path := filepath.Join(config, "autostart", autostartDesktopName)
	_ = os.Remove(path)

	if autostartEnabled() {
		t.Fatal("autostart enabled before any entry was written")
	}
	if err := setAutostart(true); err != nil {
		t.Fatalf("enable autostart: %v", err)
	}
	if !autostartEnabled() {
		t.Fatal("autostart not enabled after write")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read autostart entry: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "Type=Application") ||
		!strings.Contains(text, "X-GNOME-Autostart-enabled=true") ||
		!strings.Contains(text, "Exec=\"") {
		t.Fatalf("autostart entry missing required keys:\n%s", text)
	}
	if err := setAutostart(false); err != nil {
		t.Fatalf("disable autostart: %v", err)
	}
	if autostartEnabled() {
		t.Fatal("autostart still enabled after removal")
	}
}

func TestDesktopExecQuoteEscapesReservedCharacters(t *testing.T) {
	got := desktopExecQuote(`/opt/Ink Bridge/$bin"x` + "`")
	want := `"/opt/Ink Bridge/\\$bin\\"x\\` + "`" + `"`
	if got != want {
		t.Fatalf("desktopExecQuote = %q, want %q", got, want)
	}
}

func TestDesktopExecQuoteEscapesLiteralBackslashTwice(t *testing.T) {
	got := desktopExecQuote(`/opt/Ink\Bridge/inkbridge`)
	want := `"/opt/Ink\\\\Bridge/inkbridge"`
	if got != want {
		t.Fatalf("desktopExecQuote = %q, want %q", got, want)
	}
}

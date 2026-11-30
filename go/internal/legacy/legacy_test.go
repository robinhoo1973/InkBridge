package legacy

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCleanupRemovesPythonFilesAndLauncherOnly(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, ".local", "share", "InkBridge")
	if runtime.GOOS == "windows" {
		local := filepath.Join(home, "AppData", "Local")
		t.Setenv("LOCALAPPDATA", local)
		app = filepath.Join(local, "Programs", "InkBridge")
	}
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"inkbridge.py", "inkbridge.sh", "kws.sh"} {
		if err := os.WriteFile(filepath.Join(app, name), []byte("python"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(home, ".local", "share", "kindle-weread-sync", "state.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(bin, "inkbridge")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec \"$HOME/.local/share/InkBridge/inkbridge.sh\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(bin, "inkbridge-other")
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho other\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := cleanupHome(home); len(got) != 4 {
		t.Fatalf("removed = %v", got)
	}
	for _, path := range []string{filepath.Join(app, "inkbridge.py"), filepath.Join(app, "inkbridge.sh"), launcher} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists", path)
		}
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("state removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated launcher removed: %v", err)
	}
}

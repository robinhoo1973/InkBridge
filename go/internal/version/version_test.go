package version

import (
	"os"
	"path/filepath"
	"testing"
)

func TestString(t *testing.T) {
	oldV, oldB := Version, Build
	defer func() { Version, Build = oldV, oldB }()
	Version, Build = "1.2.0", "0"
	if String() != "1.2.0" {
		t.Fatal(String())
	}
	Build = "1"
	if String() != "1.2.0-r1" {
		t.Fatal(String())
	}
}

func TestLoadBuildInfoAndVersionFile(t *testing.T) {
	oldV, oldB, oldWD := Version, Build, ""
	oldWD, _ = os.Getwd()
	defer func() {
		Version, Build = oldV, oldB
		_ = os.Chdir(oldWD)
	}()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "version.txt"), []byte("2.3.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	Version, Build = "1.2.0", "0"
	Load()
	if Version != "2.3.4" || String() != "2.3.4" {
		t.Fatalf("version file load = %q %q", Version, String())
	}
	info := `{"version":"2.3.4","build":9}`
	if err := os.WriteFile(filepath.Join(dir, "build-info.json"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	Version, Build = "1.2.0", "0"
	Load()
	if String() != "2.3.4-r9" {
		t.Fatalf("build-info load = %q", String())
	}
}

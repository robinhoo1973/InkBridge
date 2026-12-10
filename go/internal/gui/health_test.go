package gui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeWritableDir(t *testing.T) {
	if err := probeWritableDir(t.TempDir()); err != nil {
		t.Fatalf("writable temp dir rejected: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := probeWritableDir(missing); err == nil {
		t.Fatal("missing state dir was reported writable")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := probeWritableDir(file); err == nil {
		t.Fatal("regular file was reported as a writable directory")
	}
}

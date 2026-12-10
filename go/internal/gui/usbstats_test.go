package gui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReadUSBStatsCountsLibraryAndSpace(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(filepath.Join(docs, "三体.sdr"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "三体.sdr", "decoy.azw3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"三体.azw3", "购买书.kfx", "notes.txt", "My Clippings.txt"} {
		if err := os.WriteFile(filepath.Join(docs, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(docs, "zero.azw3"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(docs, "三体.azw3")}
	s := readUSBStats(context.Background(), root, paths)
	if s.DocsWeRead+s.DocsOther != 3 || s.DocsWeRead != 1 || s.DocsOther != 2 {
		t.Fatalf("docs total=%d weRead=%d other=%d", s.DocsWeRead+s.DocsOther, s.DocsWeRead, s.DocsOther)
	}
	if s.Sidecars != 1 {
		t.Fatalf("sidecars = %d", s.Sidecars)
	}
	if !s.Clippings {
		t.Fatal("My Clippings.txt not detected")
	}
	if s.SpaceErr != nil || s.TotalBytes == 0 {
		t.Fatalf("space err=%v total=%d", s.SpaceErr, s.TotalBytes)
	}
}

func TestUSBStatsMissingDocuments(t *testing.T) {
	s := readUSBStats(context.Background(), t.TempDir(), nil)
	if s.ScanErr == nil {
		t.Fatal("missing documents directory should surface a scan error")
	}
}

package convert

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestConvertCopyState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake converter is Unix-only")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(bin, "ebook-convert")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho converted > \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	epub := filepath.Join(dir, "book.epub")
	staged := filepath.Join(dir, "stage", "book.azw3")
	if err := os.WriteFile(epub, []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者", EPUBPath: epub, Staged: staged, Status: "待转换"}
	if err := ConvertBook(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(staged); err != nil || string(data) != "converted\n" {
		t.Fatalf("staged = %q, %v", data, err)
	}
	root := filepath.Join(dir, "kindle")
	if err := os.MkdirAll(filepath.Join(root, "documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CopyBookToShelf(b, root); err != nil {
		t.Fatal(err)
	}
	if b.Shelf != filepath.Join(root, "documents", "书名.azw3") {
		t.Fatalf("shelf = %s", b.Shelf)
	}
	if _, err := os.Stat(b.Shelf + ".part"); !os.IsNotExist(err) {
		t.Fatalf("part file left behind")
	}
	stateData := map[string]any{}
	if err := RecordState(b, stateData); err != nil {
		t.Fatal(err)
	}
	books := stateData["books"].(map[string]any)
	if books["b1"] == nil {
		t.Fatalf("state = %#v", stateData)
	}
}

func TestFatName(t *testing.T) {
	if got, want := FatName(`a/b:c*?`), "a_b_c__"; got != want {
		t.Fatalf("FatName = %q, want %q", got, want)
	}
	if got := FatName("..."); got != "untitled" {
		t.Fatalf("FatName empty = %q", got)
	}
}

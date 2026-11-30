package omni

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBestChapter(t *testing.T) {
	chapters := []map[string]any{
		{"chapterUid": float64(1), "title": "第一章"},
		{"chapterUid": float64(2), "title": "第二章"},
	}
	ch := BestChapter("第一章", chapters)
	if ch == nil || chapterUID(ch) != 1 {
		t.Fatalf("chapter = %#v", ch)
	}
}

func TestJSONAndFind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake CLI is Unix-only")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "weread-omni")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '{\"ok\":true} trailing'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEREAD_OMNI", bin)
	if Find(dir) != bin {
		t.Fatalf("Find = %s", Find(dir))
	}
	v, err := JSON(dir, "doctor")
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := v.(map[string]any); !ok || m["ok"] != true {
		t.Fatalf("JSON = %#v", v)
	}
}

func TestQueryEscape(t *testing.T) {
	if got := queryEscape("a b~c"); got != "a+b~c" {
		t.Fatalf("queryEscape = %q", got)
	}
}

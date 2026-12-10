package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	want := map[string]any{"books": map[string]any{"1": map[string]any{"title": "书名"}}}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got := Load(path, map[string]any{})
	books, ok := got["books"].(map[string]any)
	if !ok || books["1"] == nil {
		t.Fatalf("round-trip = %#v", got)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind")
	}
	if leftovers, err := filepath.Glob(filepath.Join(dir, ".state.json.tmp-*")); err != nil || len(leftovers) != 0 {
		t.Fatalf("unique temp file left behind: %v err=%v", leftovers, err)
	}
	if def := Load(filepath.Join(dir, "missing.json"), "default"); def != "default" {
		t.Fatalf("missing default = %#v", def)
	}
}

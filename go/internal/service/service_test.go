package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func newTestApp(t *testing.T) (*App, string, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "kindle")
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	epub := filepath.Join(cache, "测试 - full.epub")
	if err := os.WriteFile(epub, []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"测试","author":"作者","generator_version":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
	stateData := map[string]any{"books": map[string]any{
		"b1": map[string]any{"shelf_size": 1},
	}}
	app := Adopt(root, paths, stateData, map[string]any{"annotations": map[string]any{}}, "", nil)
	return app, root, epub
}

func TestCatalogLocalAndDeleteKOReader(t *testing.T) {
	app, _, epub := newTestApp(t)
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].BookID != "b1" || !books[0].OnKOReader {
		t.Fatalf("catalog = %#v", books)
	}
	sidecar := filepath.Join(filepath.Dir(epub), "测试 - full.sdr")
	if err := os.MkdirAll(sidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteKOReader(books[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(epub); !os.IsNotExist(err) {
		t.Fatal("EPUB was not deleted")
	}
	if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
		t.Fatal("sidecar was not deleted")
	}
}

func TestDeleteKindleClearsState(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(root, "documents", "测试.sdr")
	if err := os.MkdirAll(sidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf}
	if err := app.DeleteKindle(book); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shelf); !os.IsNotExist(err) {
		t.Fatal("shelf file was not deleted")
	}
	if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
		t.Fatal("shelf sidecar was not deleted")
	}
	books := app.State["books"].(map[string]any)
	entry := books["b1"].(map[string]any)
	if entry["shelf_size"] != nil {
		t.Fatalf("shelf_size = %#v, want nil", entry["shelf_size"])
	}
}

func TestGeneratedByCurrent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"generator_version":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !generatedByCurrent(dir) {
		t.Fatal("current generator not recognized")
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"generator_version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if generatedByCurrent(dir) {
		t.Fatal("old generator recognized as current")
	}
	if err := os.Remove(filepath.Join(dir, "metadata.json")); err != nil {
		t.Fatal(err)
	}
	if generatedByCurrent(dir) {
		t.Fatal("missing metadata recognized as current")
	}
}

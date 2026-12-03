package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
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
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"测试","author":"作者","generator_version":5,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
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

func TestCatalogLoadsPublicCount(t *testing.T) {
	app, _, _ := newTestApp(t)
	if err := annotations.SavePublic(app.Paths.StateDir, "b1", []model.Annotation{{
		Key: "pub:b1:review:r1", Visibility: "public", SourceKind: "review",
	}}); err != nil {
		t.Fatal(err)
	}
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].PublicNotes != 1 {
		t.Fatalf("catalog public count = %#v", books)
	}
}

func TestCatalogLocalAndDeleteLegacyKOReader(t *testing.T) {
	app, _, epub := newTestApp(t)
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].BookID != "b1" || books[0].OnKOReader {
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
	staged := filepath.Join(app.Paths.StageDir, "b1.azw3")
	if err := os.MkdirAll(filepath.Dir(staged), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "documents", "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("store-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	book := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf, Staged: staged}
	if err := app.DeleteKindle(book); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(alias); err != nil {
		t.Fatalf("ASIN alias was touched by DeleteKindle: %v", err)
	}
	if _, err := os.Stat(shelf); !os.IsNotExist(err) {
		t.Fatal("shelf file was not deleted")
	}
	if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
		t.Fatal("shelf sidecar was not deleted")
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("staged AZW3 was not deleted")
	}
	books := app.State["books"].(map[string]any)
	entry := books["b1"].(map[string]any)
	if entry["shelf_size"] != nil {
		t.Fatalf("shelf_size = %#v, want nil", entry["shelf_size"])
	}
	if entry["azw3_size"] != nil {
		t.Fatalf("azw3_size = %#v, want nil", entry["azw3_size"])
	}
}

func TestCoverReadsLegacyCacheWithoutSession(t *testing.T) {
	app, _, _ := newTestApp(t)
	dir := filepath.Join(app.Paths.StateDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("\x89PNG\r\n\x1a\nlegacy-cover")
	if err := os.WriteFile(filepath.Join(dir, "b1.png"), want, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := app.Cover(context.Background(), &model.Book{BookID: "b1"})
	if err != nil {
		t.Fatalf("legacy cover cache not used: %v", err)
	}
	if string(got) != string(want) {
		t.Fatal("legacy cover bytes changed")
	}
}

func TestGeneratedByCurrent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"generator_version":5,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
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

func TestWriteNoteCounts(t *testing.T) {
	app, _, epub := newTestApp(t)
	if err := annotations.Save(app.Paths.StateDir, "b1", []model.Annotation{{Key: "w:b1:1", IsMine: true}}); err != nil {
		t.Fatal(err)
	}
	if err := annotations.SavePublic(app.Paths.StateDir, "b1", []model.Annotation{{Key: "pub:b1:review:1", Visibility: "public"}}); err != nil {
		t.Fatal(err)
	}
	app.writeNoteCounts(filepath.Dir(epub), &model.Book{BookID: "b1", Title: "书", Author: "作者"})
	meta := state.Load(filepath.Join(filepath.Dir(epub), "metadata.json"), map[string]any{})
	if meta["my_notes"] != float64(1) || meta["public_notes"] != float64(1) {
		t.Fatalf("metadata counts = %#v", meta)
	}
	book := &model.Book{BookID: "b1", Title: "书", Author: "作者"}
	dir := filepath.Dir(epub)
	if !app.noteCountsCurrent(dir, book) {
		t.Fatal("fresh note counts not recognized")
	}
	if err := annotations.SavePublic(app.Paths.StateDir, "b1", []model.Annotation{
		{Key: "pub:b1:review:1", Visibility: "public"},
		{Key: "pub:b1:review:2", Visibility: "public"},
	}); err != nil {
		t.Fatal(err)
	}
	if app.noteCountsCurrent(dir, book) {
		t.Fatal("note count change was not detected")
	}
}

func TestMarkNotesSynced(t *testing.T) {
	app, _, _ := newTestApp(t)
	recs := []notes.Record{{Key: "b1:key1", Text: "已有划线"}}
	if err := app.MarkNotesSynced(&model.Book{BookID: "b1"}, recs); err != nil {
		t.Fatal(err)
	}
	ann := app.Ledger["annotations"].(map[string]any)
	entry, _ := ann["b1:key1"].(map[string]any)
	if entry == nil || entry["cloud_present"] != true {
		t.Fatalf("ledger = %#v", ann)
	}
}

func TestRemoveIntermediateEPUBKeepsIndex(t *testing.T) {
	app, _, _ := newTestApp(t)
	dir := t.TempDir()
	ep := filepath.Join(dir, "book.epub")
	if err := epub.BuildNotesBook("b1", "书名", "作者", ep, []model.Annotation{{Text: "alpha text here"}}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "书名", EPUBPath: ep, CacheDir: dir}
	app.removeIntermediateEPUB(b)
	if b.EPUBPath != "" {
		t.Fatalf("EPUBPath = %q", b.EPUBPath)
	}
	if _, err := os.Stat(ep); !os.IsNotExist(err) {
		t.Fatal("intermediate EPUB was not deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "epub-index.json")); err != nil {
		t.Fatal("chapter index missing")
	}
}

func TestCoverlessBuildIsNotMarkedCurrent(t *testing.T) {
	dir := t.TempDir()
	a := &App{Paths: config.Paths{StateDir: dir}}
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}

	if err := a.saveBookMetadata(dir, b, filepath.Join(dir, "base.epub"), 0, 0, false); err != nil {
		t.Fatal(err)
	}
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if _, ok := meta["generator_version"]; ok {
		t.Fatalf("coverless build marked current: %#v", meta)
	}
	if meta["cover_embedded"] != false {
		t.Fatalf("cover_embedded = %#v", meta["cover_embedded"])
	}

	// A later note-count write must not promote the coverless build either.
	a.writeNoteCounts(dir, b)
	meta = state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if _, ok := meta["generator_version"]; ok {
		t.Fatalf("writeNoteCounts promoted a coverless build: %#v", meta)
	}

	if err := a.saveBookMetadata(dir, b, filepath.Join(dir, "base.epub"), 0, 0, true); err != nil {
		t.Fatal(err)
	}
	meta = state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if got := fmt.Sprint(meta["generator_version"]); got != fmt.Sprint(epub.GeneratorVersion) {
		t.Fatalf("generator_version = %s, want %d", got, epub.GeneratorVersion)
	}
}

func TestRemoveStandaloneNotesBook(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "azw3")
	notesDir := filepath.Join(dir, "notes", "b1")
	cache := filepath.Join(dir, "epub", "b1")
	docs := filepath.Join(dir, "documents")
	for _, d := range []string{stage, notesDir, cache, docs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(docs, "书名.azw3")
	companion := filepath.Join(docs, "书名 - 读书笔记.azw3")
	files := []string{
		main, companion, companion + ".sdr/CR!x",
		filepath.Join(stage, "b1-notes.azw3"),
		filepath.Join(notesDir, "weread-notes.epub"),
		filepath.Join(cache, "书名 - 读书笔记.epub"),
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{Paths: config.Paths{StageDir: stage, NotesDir: filepath.Join(dir, "notes")}}
	b := &model.Book{BookID: "b1", Title: "书名", EPUBPath: filepath.Join(cache, "书名 - full.epub"), CacheDir: cache, Shelf: main}
	os.WriteFile(b.EPUBPath, []byte("epub"), 0o644)
	a.removeStandaloneNotes(b)
	for _, f := range files[1:] {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("companion still exists: %s", f)
		}
	}
	if _, err := os.Stat(main); err != nil {
		t.Fatalf("main book was removed: %v", err)
	}
}

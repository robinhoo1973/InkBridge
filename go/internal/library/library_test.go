package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestScanAndAttach(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	epub := filepath.Join(cache, "书名 - full.epub")
	if err := os.WriteFile(epub, []byte("epub-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","author":"作者","generator_version":5,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	shelf := filepath.Join(docs, "书名.azw3")
	if err := os.WriteFile(shelf, []byte("azw3-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig(stateDir)
	epubInfo, err := os.Stat(epub)
	if err != nil {
		t.Fatal(err)
	}
	stateData := map[string]any{"books": map[string]any{
		"b1": map[string]any{
			"epub_size":  float64(epubInfo.Size()),
			"epub_mtime": float64(epubInfo.ModTime().Unix()),
			"shelf_size": float64(9),
		},
	}}
	books := ScanBooks(root, stateData, cfg)
	if len(books) != 1 || books[0].Status != "已入书架" {
		t.Fatalf("books = %#v", books)
	}
	clipPath := filepath.Join(docs, "My Clippings.txt")
	text := "书名 (作者)\r\n- 您的位置 #10-12 | 添加于 2026-11-20\r\n高亮\r\n==========\r\n"
	if err := os.WriteFile(clipPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger := map[string]any{"annotations": map[string]any{}}
	refreshed, _, _, _ := RefreshLibrary(root, stateData, ledger, nil, cfg, false)
	if len(refreshed) != 1 || refreshed[0].NotesCount != 1 || len(refreshed[0].NewNotes) != 1 {
		t.Fatalf("notes = %#v", refreshed)
	}
}

func TestBuildCatalogWarnsOnASINAliases(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(docs, "书名_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("store"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig(t.TempDir())
	out := BuildCatalog(root, []*model.Book{{BookID: "1", Title: "书名"}}, nil, cfg)
	if len(out) != 1 || len(out[0].AliasPaths) != 1 || out[0].AliasPaths[0] != alias {
		t.Fatalf("aliases = %#v", out)
	}
}

func TestSplitASINSuffix(t *testing.T) {
	if base, ok := splitASINSuffix("书名_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456"); !ok || base != "书名" {
		t.Fatalf("base=%q ok=%v", base, ok)
	}
	if base, ok := splitASINSuffix("书名_B012345678"); !ok || base != "书名" {
		t.Fatalf("10-char ASIN base=%q ok=%v", base, ok)
	}
	if _, ok := splitASINSuffix("普通_书名"); ok {
		t.Fatal("short underscore suffix must not be treated as an ASIN")
	}
}

func TestStateCacheOverridesLegacyKindleCache(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	legacy := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":5,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(stateDir, "epub", "b1")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":5,"my_notes":0,"public_notes":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := annotations.SavePublic(stateDir, "b1", []model.Annotation{
		{Key: "pub:b1:1", Visibility: "public"},
		{Key: "pub:b1:2", Visibility: "public"},
	}); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 {
		t.Fatalf("books = %#v", books)
	}
	if books[0].CacheDir != current {
		t.Fatalf("cache dir = %s, want %s", books[0].CacheDir, current)
	}
	if books[0].Stale || books[0].LocalPublicNotes != 2 {
		t.Fatalf("stale legacy cache won: %#v", books[0])
	}
}

func TestBuildCatalogSortsByTitle(t *testing.T) {
	root := t.TempDir()
	cfg := DefaultConfig(t.TempDir())
	local := []*model.Book{{BookID: "1", Title: "B"}, {BookID: "2", Title: "A"}}
	out := BuildCatalog(root, local, nil, cfg)
	if len(out) != 2 || out[0].Title != "A" || out[1].Title != "B" {
		t.Fatalf("catalog order = %#v", out)
	}
}

func TestBuildCatalog(t *testing.T) {
	root := t.TempDir()
	cfg := DefaultConfig(t.TempDir())
	local := []*model.Book{{BookID: "1", Title: "本地"}}
	remote := []*model.Book{{BookID: "1", Title: "网络", CoverURL: "cover"}, {BookID: "2", Title: "新书", Staged: filepath.Join(root, "x.azw3")}}
	out := BuildCatalog(root, local, remote, cfg)
	if len(out) != 2 {
		t.Fatalf("catalog = %#v", out)
	}
	var merged *model.Book
	for _, b := range out {
		if b.BookID == "1" {
			merged = b
		}
	}
	if merged == nil || !merged.InWeRead || merged.CoverURL != "cover" {
		t.Fatalf("catalog = %#v", out)
	}
}

func TestOldGeneratorMarksStale(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "书名 - full.epub"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 || !books[0].Stale || books[0].Status != "有更新" {
		t.Fatalf("old generator book = %#v", books)
	}
}

func TestNoteCountMismatchMarksStale(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "书名 - full.epub"), []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := `{"book_id":"b1","title":"书名","generator_version":5,"my_notes":0,"public_notes":0}`
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 || books[0].Stale {
		t.Fatalf("baseline book = %#v", books)
	}
	if err := annotations.SavePublic(stateDir, "b1", []model.Annotation{{Key: "pub:b1:review:1", Visibility: "public"}}); err != nil {
		t.Fatal(err)
	}
	books = ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 || !books[0].Stale || books[0].Status != "有更新" {
		t.Fatalf("mismatch book = %#v", books)
	}
}

func TestScanMetadataWithoutIntermediateEPUB(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"book_id":"b1","title":"书名","generator_version":5,"my_notes":0,"public_notes":0}`
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 || books[0].EPUBPath != "" || books[0].BookID != "b1" {
		t.Fatalf("metadata-only book = %#v", books)
	}
}

func TestScanLocalAZW3RejectsZeroByte(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	epub := filepath.Join(cache, "书名 - full.epub")
	if err := os.WriteFile(epub, []byte("epub-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig(stateDir)
	if err := os.MkdirAll(cfg.StageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(cfg.StageDir, "b1.azw3")
	if err := os.WriteFile(staged, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{"books": map[string]any{}}, cfg)
	if len(books) != 1 {
		t.Fatalf("books = %#v", books)
	}
	if books[0].LocalAZW3 {
		t.Fatal("zero-byte staged AZW3 counted as local")
	}
	if err := os.WriteFile(staged, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	books = ScanBooks(root, map[string]any{"books": map[string]any{}}, cfg)
	if !books[0].LocalAZW3 {
		t.Fatal("non-empty staged AZW3 not counted as local")
	}
}

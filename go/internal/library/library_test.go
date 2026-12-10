package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","author":"作者","generator_version":6,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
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
	if base, ok := splitASINSuffix("书名_b012345678"); !ok || base != "书名" {
		t.Fatalf("lower-case ASIN base=%q ok=%v", base, ok)
	}
	if base, ok := splitASINSuffix("书名_abcdefghijklmnopqrstuvwxyz123456"); !ok || base != "书名" {
		t.Fatalf("lower-case content hash base=%q ok=%v", base, ok)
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
	if err := os.WriteFile(filepath.Join(legacy, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(stateDir, "epub", "b1")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":2}`), 0o644); err != nil {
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
	if books[0].LocalHotNotes != -1 || books[0].LocalFriendNotes != -1 {
		t.Fatalf("missing split metadata must be unknown: %#v", books[0])
	}
}

func TestBuildCatalogRemoteOnlyHasUnknownLocalSplit(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	remote := &model.Book{BookID: "remote", Title: "远程书"}
	out := BuildCatalog(root, nil, []*model.Book{remote}, DefaultConfig(stateDir))
	if len(out) != 1 || out[0].LocalHotNotes != -1 || out[0].LocalFriendNotes != -1 {
		t.Fatalf("remote-only local split = %#v", out)
	}
}

func TestScanBooksSplitsPublicCounts(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	dir := filepath.Join(stateDir, "epub", "b1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":3,"hot_notes":1,"friend_notes":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := annotations.SavePublic(stateDir, "b1", []model.Annotation{
		{Key: "best", Visibility: "public", SourceKind: "bestbookmark"},
		{Key: "thought", Visibility: "public", SourceKind: "thought"},
		{Key: "unknown", Visibility: "public", SourceKind: ""},
	}); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 {
		t.Fatalf("books = %#v", books)
	}
	b := books[0]
	if b.PublicNotes != 3 || b.HotNotes != 1 || b.FriendNotes != 2 {
		t.Fatalf("remote public split = total:%d hot:%d friend:%d", b.PublicNotes, b.HotNotes, b.FriendNotes)
	}
	if b.LocalHotNotes != 1 || b.LocalFriendNotes != 2 {
		t.Fatalf("local split = hot:%d friend:%d", b.LocalHotNotes, b.LocalFriendNotes)
	}
	if total, hot, friend, known := publicNoteCounts(stateDir, "missing"); total != 0 || hot != 0 || friend != 0 || !known {
		t.Fatalf("missing public counts = %d/%d/%d known=%v", total, hot, friend, known)
	}
}

func TestStateCacheWithoutMetadataPreferredByEPUB(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	legacy := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(stateDir, "epub", "b1")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatal(err)
	}
	epubPath := filepath.Join(current, "书名 - full.epub")
	if err := os.WriteFile(epubPath, []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	books := ScanBooks(root, map[string]any{}, DefaultConfig(stateDir))
	if len(books) != 1 {
		t.Fatalf("books = %#v", books)
	}
	if books[0].CacheDir != current || books[0].EPUBPath != epubPath {
		t.Fatalf("metadata-less state cache lost: %#v", books[0])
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
	meta := `{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":0}`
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
	meta := `{"book_id":"b1","title":"书名","generator_version":6,"my_notes":0,"public_notes":0}`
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
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","generator_version":6}`), 0o644); err != nil {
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

func TestCleanupOrphanSidecarsKeepsInFlightDownloads(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		partial, stem string
	}{
		{"book_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.tmp_content.partial", "book_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456"},
		{"book2.partial", "book2"},
		{"book3.part", "book3"},
	}
	for _, tc := range cases {
		if err := os.WriteFile(filepath.Join(docs, tc.partial), []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(docs, tc.stem+".sdr"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := CleanupOrphanSidecars(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Fatalf("in-flight sidecars were removed: %#v", removed)
	}
	for _, tc := range cases {
		if _, err := os.Stat(filepath.Join(docs, tc.stem+".sdr")); err != nil {
			t.Fatalf("in-flight sidecar missing for %s: %v", tc.partial, err)
		}
	}
}

func TestCleanupOrphanSidecars(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		path := filepath.Join(docs, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("valid.azw3", "book")
	validSDR := filepath.Join(docs, "valid.sdr")
	if err := os.MkdirAll(filepath.Join(validSDR, "stale_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.sdr"), 0o755); err != nil {
		t.Fatal(err)
	}
	keepNested := filepath.Join(validSDR, "keep_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.sdr")
	if err := os.MkdirAll(keepNested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keepNested, "x.azw3f"), []byte("pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	write("self.azw3", "book")
	selfNested := filepath.Join(docs, "self.sdr", "self.sdr")
	if err := os.MkdirAll(selfNested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(selfNested, "x.azw3f"), []byte("pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	write("My Clippings.txt", "clips")
	myClippingsSDR := filepath.Join(docs, "My Clippings.sdr")
	if err := os.MkdirAll(myClippingsSDR, 0o755); err != nil {
		t.Fatal(err)
	}
	orphanUSB := filepath.Join(docs, "orphan.sdr")
	if err := os.MkdirAll(orphanUSB, 0o755); err != nil {
		t.Fatal(err)
	}
	orphanCloud := filepath.Join(docs, "cloud_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.sdr")
	if err := os.MkdirAll(orphanCloud, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanCloud, "x.azw3f"), []byte("pos"), 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := CleanupOrphanSidecars(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 4 {
		t.Fatalf("removed = %#v, want 4", removed)
	}
	for _, path := range []string{orphanUSB, orphanCloud} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan sidecar still exists: %s", path)
		}
	}
	if _, err := os.Stat(filepath.Join(validSDR, "stale_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.sdr")); !os.IsNotExist(err) {
		t.Fatal("nested stale sidecar still exists")
	}
	if _, err := os.Stat(validSDR); err != nil {
		t.Fatalf("valid sidecar removed: %v", err)
	}
	if _, err := os.Stat(keepNested); !os.IsNotExist(err) {
		t.Fatal("nested sidecar was not flattened")
	}
	if _, err := os.Stat(filepath.Join(validSDR, "x.azw3f")); err != nil {
		t.Fatalf("nested position data was not preserved: %v", err)
	}
	if _, err := os.Stat(myClippingsSDR); err != nil {
		t.Fatalf("My Clippings sidecar removed: %v", err)
	}
	if _, err := os.Stat(selfNested); err != nil {
		t.Fatalf("normal self-nested KFX sidecar removed: %v", err)
	}
}

func TestApplyNoteMismatchSkipsAccountLessJSONWithHash(t *testing.T) {
	dir := t.TempDir()
	if err := annotations.Save(dir, "b1", []model.Annotation{{Key: "k1"}, {Key: "k2"}}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1"}
	meta := map[string]any{"note_hash": "stale-hash", "my_notes": 0, "public_notes": 0}
	applyNoteMismatch(b, meta, dir)
	if b.Stale || b.NotesOutOfSync {
		t.Fatalf("account-less JSON overrode a hash-scoped build: %#v", b)
	}
}

func TestScanBooksDoesNotDeleteFiles(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	book := filepath.Join(docs, "book.azw3")
	orphan := filepath.Join(docs, "orphan.sdr")
	partial := filepath.Join(docs, "unrelated.part")
	if err := os.WriteFile(book, []byte("book"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partial, []byte("user-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(partial, old, old); err != nil {
		t.Fatal(err)
	}
	_ = ScanBooks(root, map[string]any{}, DefaultConfig(t.TempDir()))
	for _, path := range []string{book, orphan, partial} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("read-only scan removed %s: %v", path, err)
		}
	}
}

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/cache"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
	"github.com/robinhoo1973/go-epub"
	"github.com/robinhoo1973/go-state"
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
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"测试","author":"作者","generator_version":6,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
	// NewSession falls back to the eink client tokens when no account has
	// been scanned. A clean CI/dev host has none, so provide a fixture
	// instead of depending on the developer's ~/.config/weread.
	wereadDir := filepath.Join(dir, "weread")
	accountDir := filepath.Join(wereadDir, "accounts", "default", "clients")
	if err := os.MkdirAll(accountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	eink := []byte(`{"eink":{"vid":"test-vid","accessToken":"test-access","refreshToken":"test-refresh"}}`)
	if err := os.WriteFile(filepath.Join(accountDir, "eink.json"), eink, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEREAD_CONFIG_DIR", wereadDir)

	stateData := map[string]any{"books": map[string]any{
		"b1": map[string]any{"shelf_size": 1},
	}}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Keep tests off the real WeRead network; the app already honors this
	// marker as "logged out".
	if err := os.WriteFile(filepath.Join(stateDir, "logged-out"), []byte("test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := Adopt(root, paths, stateData, map[string]any{"annotations": map[string]any{}}, "", nil)
	// Adopt opens the SQLite cache; close it before TempDir cleanup (Windows
	// cannot remove files that still have open handles).
	t.Cleanup(app.Close)
	return app, root, epub
}

func TestCatalogLoadsSplitPublicCounts(t *testing.T) {
	app, _, epub := newTestApp(t)
	if err := annotations.SavePublic(app.Paths.StateDir, "b1", []model.Annotation{
		{Key: "pub:b1:best:1", Visibility: "public", SourceKind: "bestbookmark"},
		{Key: "pub:b1:thought:1", Visibility: "public", SourceKind: "thought"},
		{Key: "pub:b1:review:r1", Visibility: "public", SourceKind: "review"},
	}); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(filepath.Dir(epub), "metadata.json")
	meta := state.Load(metaPath, map[string]any{})
	meta["hot_notes"], meta["friend_notes"] = 1, 2
	if err := state.Save(metaPath, meta); err != nil {
		t.Fatal(err)
	}
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].PublicNotes != 3 || books[0].HotNotes != 1 || books[0].FriendNotes != 2 {
		t.Fatalf("catalog public counts = %#v", books)
	}
	if books[0].LocalHotNotes != 1 || books[0].LocalFriendNotes != 2 {
		t.Fatalf("catalog local split = %#v", books[0])
	}
}

func TestBuildMetadataPersistsPublicSplit(t *testing.T) {
	app, _, epub := newTestApp(t)
	dir := filepath.Dir(epub)
	anns := []model.Annotation{
		{Key: "best", Visibility: "public", SourceKind: "bestbookmark"},
		{Key: "thought", Visibility: "public", SourceKind: "thought"},
		{Key: "unknown", Visibility: "public", SourceKind: ""},
	}
	if err := app.saveNotesCache("b1", noteKindPublic, anns); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: dir}
	app.writeNoteCounts(dir, b)
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if fmt.Sprint(meta["my_notes"]) != "0" || fmt.Sprint(meta["public_notes"]) != "3" ||
		fmt.Sprint(meta["hot_notes"]) != "1" || fmt.Sprint(meta["friend_notes"]) != "2" {
		t.Fatalf("writeNoteCounts metadata = %#v", meta)
	}
	if err := app.saveBookMetadata(dir, b, filepath.Join(dir, "base.epub"), 0, 3, true, noteDigest(nil, nil)); err != nil {
		t.Fatal(err)
	}
	meta = state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if fmt.Sprint(meta["my_notes"]) != "0" || fmt.Sprint(meta["public_notes"]) != "3" ||
		fmt.Sprint(meta["hot_notes"]) != "1" || fmt.Sprint(meta["friend_notes"]) != "2" {
		t.Fatalf("saveBookMetadata metadata = %#v", meta)
	}
}

func TestPullPublicNotesSetsSplitCounts(t *testing.T) {
	app, _, _ := newTestApp(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/web/book/bestbookmarks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"bestBookMarks":{"items":[{"bookmarkId":"bm1","chapterUid":1,"chapterTitle":"第一章","range":"10-20","markText":"热门划线","totalCount":42}]}}`)
	})
	mux.HandleFunc("/web/book/readreviews", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"reviews":[{"range":"10-20","pageReviews":[{"review":{"reviewId":"th1","chapterUid":1,"range":"10-20","content":"书友想法","author":{"name":"李四"}}}]}]}`)
	})
	mux.HandleFunc("/web/review/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"reviews":[{"likesCount":7,"review":{"reviewId":"rv1","content":"书友书评","author":{"name":"王五"}}}]}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	session, err := weread.NewSession("")
	if err != nil {
		t.Fatal(err)
	}
	session.BaseURL = server.URL
	app.Session = session
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者"}
	anns, err := app.PullPublicNotes(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	if len(anns) != 3 || b.PublicNotes != 3 || b.HotNotes != 1 || b.FriendNotes != 2 {
		t.Fatalf("public counts = anns:%d total:%d hot:%d friend:%d %#v", len(anns), b.PublicNotes, b.HotNotes, b.FriendNotes, anns)
	}
	hot, friend := model.PublicNoteCounts(anns)
	if hot != 1 || friend != 2 {
		t.Fatalf("model split = %d/%d", hot, friend)
	}
}

func TestSyncBookReportsSplitPublicCounts(t *testing.T) {
	app, _, _ := newTestApp(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/web/book/bookmarklist", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("/web/book/bestbookmarks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"bestBookMarks":{"items":[{"bookmarkId":"bm1","chapterUid":1,"chapterTitle":"第一章","range":"10-20","markText":"热门划线","totalCount":42}]}}`)
	})
	mux.HandleFunc("/web/book/readreviews", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"reviews":[{"range":"10-20","pageReviews":[{"review":{"reviewId":"th1","chapterUid":1,"range":"10-20","content":"书友想法","author":{"name":"李四"}}}]}]}`)
	})
	mux.HandleFunc("/web/review/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("mine") == "1" {
			fmt.Fprint(w, `{"reviews":[]}`)
			return
		}
		fmt.Fprint(w, `{"reviews":[{"likesCount":7,"review":{"reviewId":"rv1","content":"书友书评","author":{"name":"王五"}}}]}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	session, err := weread.NewSession("")
	if err != nil {
		t.Fatal(err)
	}
	session.BaseURL = server.URL
	app.Session = session
	b := &model.Book{
		BookID: "b1", Title: "书名", Author: "作者",
		LocalNotes: 0, LocalPublicNotes: 3,
	}
	res, err := app.SyncBook(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.MyNotes != 0 || res.PublicNotes != 3 || res.HotNotes != 1 || res.FriendNotes != 2 {
		t.Fatalf("sync result = %#v", res)
	}
	if b.PublicNotes != 3 || b.HotNotes != 1 || b.FriendNotes != 2 {
		t.Fatalf("book counts = total:%d hot:%d friend:%d", b.PublicNotes, b.HotNotes, b.FriendNotes)
	}
}

func TestCatalogLocalAndDeleteLegacyKOReader(t *testing.T) {
	app, _, epub := newTestApp(t)
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].BookID != "b1" || books[0].OnUSBCache {
		t.Fatalf("catalog = %#v", books)
	}
	sidecar := filepath.Join(filepath.Dir(epub), "测试 - full.sdr")
	if err := os.MkdirAll(sidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteCachedBook(books[0]); err != nil {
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
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"generator_version":6,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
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
	if err := epub.BuildNotesBook("b1", "书名", "作者", ep, toEpubNotes([]model.Annotation{{Text: "alpha text here"}})); err != nil {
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
	t.Cleanup(a.Close)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}

	if err := a.saveBookMetadata(dir, b, filepath.Join(dir, "base.epub"), 0, 0, false, noteDigest(nil, nil)); err != nil {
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

	if err := a.saveBookMetadata(dir, b, filepath.Join(dir, "base.epub"), 0, 0, true, noteDigest(nil, nil)); err != nil {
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

func TestDeleteLocalNoteWinsOverCloud(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		StateDir: dir, StageDir: filepath.Join(dir, "azw3"),
		NotesDir: filepath.Join(dir, "notes"), StateFile: filepath.Join(dir, "state.json"),
		Ledger: filepath.Join(dir, "ledger.json"),
	}
	app := Adopt(filepath.Join(dir, "kindle"), paths, map[string]any{"books": map[string]any{}}, map[string]any{"annotations": map[string]any{}}, "", nil)
	t.Cleanup(app.Close)
	anns := []model.Annotation{{Key: "k1", Text: "保留"}, {Key: "k2", Text: "删除"}}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", "k2", true); err != nil {
		t.Fatal(err)
	}
	got, err := app.loadNotesCache("b1", noteKindMine)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Key != "k1" {
		t.Fatalf("cache after delete = %#v", got)
	}
	dead, err := app.noteTombstones("b1")
	if err != nil || !dead["k2"] {
		t.Fatalf("tombstones = %#v err=%v", dead, err)
	}
	cloud := filterTombstoned([]model.Annotation{{Key: "k1"}, {Key: "k2"}}, dead)
	if len(cloud) != 1 || cloud[0].Key != "k1" {
		t.Fatalf("cloud filter = %#v", cloud)
	}
}

func TestDeleteLocalNoteCanKeepCloudCopy(t *testing.T) {
	app, _, _ := newTestApp(t)
	anns := []model.Annotation{{Key: "k1", Text: "本地删除", Note: "保留云端"}}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", "k1", false); err != nil {
		t.Fatal(err)
	}
	records, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	dead, deadText, cloudDead, _ := tombstoneSets(records)
	if !dead["k1"] || !deadText[noteIdentity("本地删除", "保留云端")] {
		t.Fatalf("local filter missing: %#v", records)
	}
	if cloudDead["k1"] {
		t.Fatalf("local-only delete would delete cloud: %#v", records)
	}
}

func TestTombstoneCloudDeleteRequiresSameKey(t *testing.T) {
	app, _, _ := newTestApp(t)
	anns := []model.Annotation{
		{Key: "w:b1:1:10-20", ChapterUID: 1, Text: "同一段文字", Note: "想法"},
		{Key: "w:b1:2:30-40", ChapterUID: 2, Text: "同一段文字", Note: "想法"},
	}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", anns[0].Key, true); err != nil {
		t.Fatal(err)
	}
	records, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	// The second annotation has the same text/thought in another chapter. A
	// text identity match must not trigger a cloud deletion; before the fix
	// this reached DeleteAnnotation with no session and failed.
	if _, err := app.reconcileTombstoned(context.Background(), &model.Book{BookID: "b1"}, anns[1:], records, true); err != nil {
		t.Fatalf("same-text different-key annotation triggered a cloud delete: %v", err)
	}
}

func TestTombstoneSameKeyRecreatedNoteSurvives(t *testing.T) {
	app, _, _ := newTestApp(t)
	key := "w:b1:1:10-20"
	anns := []model.Annotation{{
		Key: key, ChapterUID: 1, Text: "同一段文字", Note: "想法",
		RemoteID: "bm-old", CreatedAt: 100,
	}}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", key, true); err != nil {
		t.Fatal(err)
	}
	records, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	cloud := []model.Annotation{{
		Key: key, ChapterUID: 1, Text: "同一段文字", Note: "想法",
		RemoteID: "bm-new", CreatedAt: 200,
	}}
	got, err := app.reconcileTombstoned(context.Background(), &model.Book{BookID: "b1"}, cloud, records, true)
	if err != nil {
		t.Fatalf("re-created note triggered a cloud delete: %v", err)
	}
	if len(got) != 1 || got[0].RemoteID != "bm-new" {
		t.Fatalf("re-created note was hidden: %#v", got)
	}
	left, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("re-created tombstone was not retired: %#v", left)
	}
}

func TestTombstoneSameObjectStillDeletesCloud(t *testing.T) {
	app, _, _ := newTestApp(t)
	key := "w:b1:1:10-20"
	ann := model.Annotation{
		Key: key, ChapterUID: 1, Text: "同一段文字", Note: "想法",
		RemoteID: "bm-old", CreatedAt: 100,
	}
	if err := app.saveNotesCache("b1", noteKindMine, []model.Annotation{ann}); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", key, true); err != nil {
		t.Fatal(err)
	}
	records, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	// A nil session makes a reached delete branch fail, proving the same
	// object still propagates deletion instead of being silently ignored.
	if _, err := app.reconcileTombstoned(context.Background(), &model.Book{BookID: "b1"}, []model.Annotation{ann}, records, true); err == nil {
		t.Fatal("same-object tombstone did not attempt a cloud delete")
	}
}

func TestTombstoneAmbiguousNeverDeletesCloud(t *testing.T) {
	app, _, _ := newTestApp(t)
	key := "w:b1:1:10-20"
	ann := model.Annotation{
		Key: key, ChapterUID: 1, Text: "同一段文字", Note: "想法",
		RemoteID: "bm-old", CreatedAt: 100,
	}
	if err := app.saveNotesCache("b1", noteKindMine, []model.Annotation{ann}); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", key, true); err != nil {
		t.Fatal(err)
	}
	records, err := app.noteTombstoneRecords("b1")
	if err != nil {
		t.Fatal(err)
	}
	cloud := []model.Annotation{{
		Key: key, ChapterUID: 1, Text: "同一段文字", Note: "想法",
		RemoteID: "bm-new", CreatedAt: 100,
	}}
	got, err := app.reconcileTombstoned(context.Background(), &model.Book{BookID: "b1"}, cloud, records, true)
	if err != nil {
		t.Fatalf("ambiguous tombstone triggered a cloud delete: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ambiguous note should stay hidden, got %#v", got)
	}
}

func TestTombstoneMatchesKindleClippingIdentity(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{StateDir: dir, StageDir: filepath.Join(dir, "azw3"), NotesDir: filepath.Join(dir, "notes"), StateFile: filepath.Join(dir, "state.json"), Ledger: filepath.Join(dir, "ledger.json")}
	app := Adopt(filepath.Join(dir, "kindle"), paths, map[string]any{"books": map[string]any{}}, map[string]any{"annotations": map[string]any{}}, "", nil)
	t.Cleanup(app.Close)
	anns := []model.Annotation{{Key: "w:b1:1:10-20", Text: "同一 段文字", Note: "想法"}}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteLocalNote("b1", anns[0].Key, true); err != nil {
		t.Fatal(err)
	}
	texts, err := app.noteTombstoneTexts("b1")
	if err != nil {
		t.Fatal(err)
	}
	ident := noteIdentity("同一段文字", "想法")
	if !texts[ident] {
		t.Fatalf("clipping identity missing: %#v", texts)
	}
	// A My Clippings record for the same highlight must be skipped even though
	// its key is b1:<sha1>, not w:b1:...
	rec := notes.Record{Key: "b1:abcdef", Text: "同一段文字", Note: "想法"}
	if !texts[noteIdentity(rec.Text, rec.Note)] {
		t.Fatal("clipping record would be re-uploaded")
	}
}

func TestReloadSessionExitsLocalOnly(t *testing.T) {
	// ReloadSession probes the native WeRead credential stores. Point them at
	// empty temp dirs so this test never reads or rewrites a developer's real
	// ~/.config/weread credentials, and never performs a network login.
	t.Setenv("WEREAD_CONFIG_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	app := &App{Paths: config.Paths{StateDir: t.TempDir()}, localOnly: true}
	app.ReloadSession()
	if app.LocalOnly() {
		t.Fatal("explicit reload must exit startup-only local mode")
	}
}

func TestFilterTombstonedTextDropsMatchingCloudNote(t *testing.T) {
	anns := []model.Annotation{
		{Key: "w:b1:1:10-20", Text: "同一 段文字", Note: "想法"},
		{Key: "w:b1:1:30-40", Text: "保留"},
	}
	dead := map[string]bool{noteIdentity("同一段文字", "想法"): true}
	got := filterTombstonedText(anns, dead)
	if len(got) != 1 || got[0].Key != "w:b1:1:30-40" {
		t.Fatalf("filtered = %#v", got)
	}
}

func TestNoteDigestTreatsNilAndEmptySlicesAlike(t *testing.T) {
	if got, want := noteDigest(nil, nil), noteDigest([]model.Annotation{}, []model.Annotation{}); got != want {
		t.Fatalf("nil/empty digest differs: %s vs %s", got, want)
	}
	if noteDigest(nil, nil) == noteDigest([]model.Annotation{{Key: "k", Text: "t"}}, nil) {
		t.Fatal("non-empty notes must change the digest")
	}
}

func TestAdoptLoadsNewerSQLiteState(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		StateDir: dir, StageDir: filepath.Join(dir, "azw3"),
		NotesDir: filepath.Join(dir, "notes"), StateFile: filepath.Join(dir, "state.json"),
		Ledger: filepath.Join(dir, "ledger.json"),
	}
	store, err := cache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAppState("state", []byte(`{"books":{"src":"db"}}`)); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	stale := map[string]any{"books": map[string]any{"src": "json"}}
	app := Adopt(filepath.Join(dir, "kindle"), paths, stale, map[string]any{"annotations": map[string]any{}}, "", nil)
	defer app.Close()
	books, _ := app.State["books"].(map[string]any)
	if books["src"] != "db" {
		t.Fatalf("Adopt ignored newer SQLite state: %#v", app.State)
	}
}

func TestStateCachePrefersNewerSnapshot(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{StateDir: dir, StateFile: filepath.Join(dir, "state.json"), Ledger: filepath.Join(dir, "ledger.json"), NotesDir: filepath.Join(dir, "notes"), StageDir: filepath.Join(dir, "azw3")}
	jsonState := map[string]any{"books": map[string]any{"src": "json"}}
	if err := state.Save(paths.StateFile, jsonState); err != nil {
		t.Fatal(err)
	}
	app := Adopt(filepath.Join(dir, "kindle"), paths, jsonState, map[string]any{"annotations": map[string]any{}}, "", nil)
	defer app.Close()
	store := app.cacheDB()
	if store == nil {
		t.Fatal("cache unavailable")
	}
	if err := store.SaveAppState("state", []byte(`{"books":{"src":"db"}}`)); err != nil {
		t.Fatal(err)
	}
	// JSON newer than SQLite: crash between the two writes.
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(paths.StateFile, future, future); err != nil {
		t.Fatal(err)
	}
	app.State = jsonState
	app.preferSQLiteState()
	books, _ := app.State["books"].(map[string]any)
	if books["src"] != "json" {
		t.Fatalf("newer JSON not preferred: %#v", app.State)
	}
	// SQLite newer than JSON: normal path.
	if err := store.SaveAppState("state", []byte(`{"books":{"src":"db"}}`)); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(paths.StateFile, past, past); err != nil {
		t.Fatal(err)
	}
	app.preferSQLiteState()
	books, _ = app.State["books"].(map[string]any)
	if books["src"] != "db" {
		t.Fatalf("newer SQLite not preferred: %#v", app.State)
	}
}

func TestOpenLocalOnlySkipsWeReadSession(t *testing.T) {
	dir := t.TempDir()
	app, err := Open(Options{
		Root:      dir,
		StateDir:  filepath.Join(dir, "state"),
		LocalOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.Session != nil {
		t.Fatal("LocalOnly startup created a WeRead session")
	}
	if !app.LocalOnly() {
		t.Fatal("LocalOnly startup did not expose local-only mode")
	}
}

func TestOpenDefersWeReadSession(t *testing.T) {
	dir := t.TempDir()
	app, err := Open(Options{
		Root:     dir,
		StateDir: filepath.Join(dir, "state"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.Session != nil {
		t.Fatal("Open initialized a WeRead session before it was needed")
	}
}

package service

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
)

func localProgressTestFixture(t *testing.T) (*App, *model.Book, int64, int64) {
	t.Helper()
	dir := t.TempDir()
	chapters := []epub.Chapter{
		{Title: "第一章", Text: "第一章开头的正文内容，用来测试位置映射。"},
		{Title: "第二章", Text: "第二章的正文内容，也用来确认章节偏移。"},
	}
	var raw []byte
	raw = append(raw, []byte("<html><head><title>t</title></head><body><p>")...)
	raw = append(raw, []byte(chapters[0].Text)...)
	raw = append(raw, []byte("</p></body></html>")...)
	raw = append(raw, []byte("<html><head><title>t</title></head><body><p>")...)
	raw = append(raw, []byte(chapters[1].Text)...)
	raw = append(raw, []byte("</p></body></html>")...)

	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := epub.SaveIndex(filepath.Join(cacheDir, "epub-index.json"), &epub.Index{Chapters: chapters}); err != nil {
		t.Fatal(err)
	}
	shelf := filepath.Join(dir, "book.azw3")
	if err := os.WriteFile(shelf, localProgressTestAZW3(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	first := int64(bytes.Index(raw, []byte("正文内容")))
	later := int64(bytes.LastIndex(raw, []byte("正文内容")))
	if first < 0 || later <= first {
		t.Fatalf("fixture positions: first=%d later=%d", first, later)
	}
	writeLocalProgressSDR(t, shelf, first)
	app := &App{Paths: config.Paths{StateDir: filepath.Join(dir, "state")}}
	book := &model.Book{BookID: "local1", Title: "本地进度", Shelf: shelf, CacheDir: cacheDir}
	return app, book, first, later
}

func localProgressTestAZW3(raw []byte) []byte {
	var azw bytes.Buffer
	header := make([]byte, 78)
	binary.BigEndian.PutUint16(header[76:], 3)
	azw.Write(header)
	record0 := make([]byte, 16)
	binary.BigEndian.PutUint16(record0[0:], 1)
	binary.BigEndian.PutUint32(record0[4:], uint32(len(raw)))
	binary.BigEndian.PutUint16(record0[8:], 1)
	offsets := make([]int, 4)
	offsets[0] = 78 + 3*8
	offsets[1] = offsets[0] + len(record0)
	offsets[2] = offsets[1] + len(raw)
	offsets[3] = offsets[2]
	for i := 0; i < 3; i++ {
		var b [8]byte
		binary.BigEndian.PutUint32(b[0:], uint32(offsets[i]))
		azw.Write(b[:])
	}
	azw.Write(record0)
	azw.Write(raw)
	return azw.Bytes()
}

func writeLocalProgressSDR(t *testing.T, bookPath string, position int64) {
	t.Helper()
	sdr := sdrPath(bookPath)
	if err := os.MkdirAll(sdr, 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x1A, 0xB1, 0x26})
	buf.WriteByte(2) // int64 header value
	binary.Write(&buf, binary.BigEndian, int64(1))
	buf.WriteByte(1) // int32 object count
	binary.Write(&buf, binary.BigEndian, int32(1))
	buf.WriteByte(0xFE)
	buf.WriteByte(0)
	binary.Write(&buf, binary.BigEndian, uint16(3))
	buf.WriteString("lpr")
	buf.WriteByte(1) // int32 version
	binary.Write(&buf, binary.BigEndian, int32(2))
	buf.WriteByte(3) // UTF position
	buf.WriteByte(0)
	positionText := strconv.FormatInt(position, 10)
	binary.Write(&buf, binary.BigEndian, uint16(len(positionText)))
	buf.WriteString(positionText)
	buf.WriteByte(2) // int64 time
	binary.Write(&buf, binary.BigEndian, int64(1700000000000))
	buf.WriteByte(0xFF)
	if err := os.WriteFile(filepath.Join(sdr, "book.azw3f"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func localProgressCacheRecord(t *testing.T, app *App, bookID string) localProgressRecord {
	t.Helper()
	cache := state.Load(app.localProgressCachePath(), localProgressCache{})
	record, ok := cache[bookID]
	if !ok {
		t.Fatalf("cache has no record for %s: %#v", bookID, cache)
	}
	return record
}

func TestRefreshLocalReadingProgressComputesAndUsesCache(t *testing.T) {
	app, book, wantPosition, _ := localProgressTestFixture(t)
	percent, err := app.RefreshLocalReadingProgress(book)
	if err != nil {
		t.Fatal(err)
	}
	if percent <= 0 || percent >= 100 {
		t.Fatalf("percent = %d", percent)
	}
	record := localProgressCacheRecord(t, app, book.BookID)
	if record.Percent != percent || record.Position != wantPosition || record.At <= 0 {
		t.Fatalf("record = %#v", record)
	}

	// A hit must not open the AZW3. Make it unreadable while preserving size
	// and mtime, then repeat the refresh.
	info, err := os.Stat(book.Shelf)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(book.Shelf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(book.Shelf, bytes.Repeat([]byte("x"), len(original)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(book.Shelf, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	cachedPercent, err := app.RefreshLocalReadingProgress(book)
	if err != nil {
		t.Fatalf("cache hit parsed AZW3: %v", err)
	}
	if cachedPercent != percent {
		t.Fatalf("cached percent = %d, want %d", cachedPercent, percent)
	}
}

func TestRefreshLocalReadingProgressInvalidatesOnShelfChange(t *testing.T) {
	app, book, _, _ := localProgressTestFixture(t)
	if _, err := app.RefreshLocalReadingProgress(book); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(book.Shelf)
	if err != nil {
		t.Fatal(err)
	}
	newMtime := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(book.Shelf, newMtime, newMtime); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RefreshLocalReadingProgress(book); err != nil {
		t.Fatal(err)
	}
	record := localProgressCacheRecord(t, app, book.BookID)
	if record.ShelfMtime != newMtime.UnixNano() {
		t.Fatalf("shelf_mtime = %d, want %d", record.ShelfMtime, newMtime.UnixNano())
	}
}

func TestRefreshLocalReadingProgressInvalidatesOnSidecarChange(t *testing.T) {
	app, book, firstPosition, laterPosition := localProgressTestFixture(t)
	if _, err := app.RefreshLocalReadingProgress(book); err != nil {
		t.Fatal(err)
	}
	before := localProgressCacheRecord(t, app, book.BookID)
	if before.Position != firstPosition {
		t.Fatalf("initial position = %d, want %d", before.Position, firstPosition)
	}
	writeLocalProgressSDR(t, book.Shelf, laterPosition)
	sdrFile := filepath.Join(sdrPath(book.Shelf), "book.azw3f")
	newMtime := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(sdrFile, newMtime, newMtime); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RefreshLocalReadingProgress(book); err != nil {
		t.Fatal(err)
	}
	after := localProgressCacheRecord(t, app, book.BookID)
	if after.Position != laterPosition {
		t.Fatalf("position after sidecar change = %d, want %d", after.Position, laterPosition)
	}
	if after.SdrMtime != newMtime.UnixNano() {
		t.Fatalf("sdr_mtime = %d, want %d", after.SdrMtime, newMtime.UnixNano())
	}
}

func TestRefreshLocalReadingProgressWithoutSidecar(t *testing.T) {
	app, book, _, _ := localProgressTestFixture(t)
	if err := os.RemoveAll(sdrPath(book.Shelf)); err != nil {
		t.Fatal(err)
	}
	percent, err := app.RefreshLocalReadingProgress(book)
	if err == nil || percent != -1 {
		t.Fatalf("percent=%d err=%v, want -1 and an error", percent, err)
	}
	if _, err := os.Stat(app.localProgressCachePath()); !os.IsNotExist(err) {
		t.Fatalf("failed refresh wrote cache: %v", err)
	}
}

func TestRefreshLocalReadingProgressRecoversCorruptCache(t *testing.T) {
	app, book, _, _ := localProgressTestFixture(t)
	if err := os.MkdirAll(app.Paths.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.localProgressCachePath(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	percent, err := app.RefreshLocalReadingProgress(book)
	if err != nil {
		t.Fatal(err)
	}
	record := localProgressCacheRecord(t, app, book.BookID)
	if record.Percent != percent {
		t.Fatalf("record = %#v, percent = %d", record, percent)
	}
}

func TestCatalogOnlyReadsLocalProgressCache(t *testing.T) {
	app, root, _ := newTestApp(t)
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].LocalReadingProgress != -1 {
		t.Fatalf("catalog without cache = %#v", books)
	}

	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("not an azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sdrPath(shelf), 0o755); err != nil {
		t.Fatal(err)
	}
	shelfSize, shelfMtime, sdrMtime, err := localProgressSignature(&model.Book{Title: "测试", Shelf: shelf})
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Save(app.localProgressCachePath(), localProgressCache{
		"b1": {
			Percent: 37, Position: 123, At: 1700000000,
			ShelfSize: shelfSize, ShelfMtime: shelfMtime, SdrMtime: sdrMtime,
		},
	}); err != nil {
		t.Fatal(err)
	}
	books, err = app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].LocalReadingProgress != 37 || books[0].LocalReadingUpdated != 1700000000 {
		t.Fatalf("catalog from cache = %#v", books)
	}

	// A stale signature must look unknown so the GUI background refresh runs.
	newMtime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(shelf, newMtime, newMtime); err != nil {
		t.Fatal(err)
	}
	books, err = app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].LocalReadingProgress != -1 {
		t.Fatalf("catalog with stale cache = %#v", books)
	}

	if err := os.WriteFile(app.localProgressCachePath(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	books, err = app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].LocalReadingProgress != -1 {
		t.Fatalf("catalog with corrupt cache = %#v", books)
	}
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
)

// BenchmarkNoteCountsCurrent measures the per-book freshness check used by
// Download, SyncBook and Catalog. It should load each note set exactly once.
func BenchmarkNoteCountsCurrent(b *testing.B) {
	dir := b.TempDir()
	root := filepath.Join(dir, "kindle")
	cacheDir := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		b.Fatal(err)
	}
	epub := filepath.Join(cacheDir, "测试 - full.epub")
	if err := os.WriteFile(epub, []byte("epub"), 0o644); err != nil {
		b.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
	app := Adopt(root, paths, map[string]any{"books": map[string]any{}}, map[string]any{"annotations": map[string]any{}}, "", nil)
	book := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: cacheDir}
	const n = 300
	mine := make([]model.Annotation, n)
	public := make([]model.Annotation, n)
	for i := range mine {
		mine[i] = model.Annotation{Key: fmt.Sprintf("mine:%d", i), Text: fmt.Sprintf("高亮文字 %d", i), Note: fmt.Sprintf("想法 %d", i)}
		public[i] = model.Annotation{Key: fmt.Sprintf("public:%d", i), Text: fmt.Sprintf("书友高亮 %d", i), Visibility: "public"}
	}
	if err := app.saveNotesCache("b1", noteKindMine, mine); err != nil {
		b.Fatal(err)
	}
	if err := app.saveNotesCache("b1", noteKindPublic, public); err != nil {
		b.Fatal(err)
	}
	meta := map[string]any{
		"generator_version": 6, "my_notes": n, "public_notes": n,
		"note_hash": app.noteHash("b1"),
	}
	if err := state.Save(filepath.Join(cacheDir, "metadata.json"), meta); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !app.noteCountsCurrent(cacheDir, book) {
			b.Fatal("note metadata unexpectedly stale")
		}
	}
}

// BenchmarkAttachDeliveriesSKUIndex measures the catalog pass that used to
// read the Kindle documents directory once per book.
func BenchmarkAttachDeliveriesSKUIndex(b *testing.B) {
	dir := b.TempDir()
	root := filepath.Join(dir, "kindle")
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		b.Fatal(err)
	}
	// Unrelated files make each per-book ReadDir expensive in the old code.
	for i := 0; i < 2000; i++ {
		path := filepath.Join(docs, fmt.Sprintf("other-%04d.azw3", i))
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
	app := Adopt(root, paths, map[string]any{"books": map[string]any{}}, map[string]any{"annotations": map[string]any{}}, "", nil)
	const books = 100
	models := make([]*model.Book, 0, books)
	for i := 0; i < books; i++ {
		sku := fmt.Sprintf("SKU%04dABCDEFGHIJKLMNOPQRST", i)
		path := filepath.Join(docs, fmt.Sprintf("书名%03d_%s.azw3", i, sku))
		if err := os.WriteFile(path, []byte("cloud"), 0o644); err != nil {
			b.Fatal(err)
		}
		if err := app.saveDelivery(model.Delivery{
			BookID: fmt.Sprintf("b%03d", i), Transport: model.TransportCloud,
			State: model.DeliverySent, SKU: sku,
		}); err != nil {
			b.Fatal(err)
		}
		models = append(models, &model.Book{BookID: fmt.Sprintf("b%03d", i), Title: fmt.Sprintf("书名%03d", i)})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.attachDeliveries(models)
	}
}

func benchmarkHashFile(b *testing.B, ctxAware bool) {
	path := filepath.Join(b.TempDir(), "book.azw3")
	if err := os.WriteFile(path, make([]byte, 20<<20), 0o644); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(20 << 20)
	b.ResetTimer()
	var digest string
	for i := 0; i < b.N; i++ {
		if ctxAware {
			h, err := fileHash(context.Background(), path)
			if err != nil {
				b.Fatal(err)
			}
			digest = h
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			b.Fatal(err)
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			b.Fatal(err)
		}
		_ = f.Close()
		digest = hex.EncodeToString(h.Sum(nil))
	}
	_ = digest
}

func BenchmarkFileHashCtxAware(b *testing.B) { benchmarkHashFile(b, true) }
func BenchmarkFileHashLegacyIO(b *testing.B) { benchmarkHashFile(b, false) }

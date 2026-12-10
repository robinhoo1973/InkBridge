package convert

import (
	"context"
	"os"
	"time"

	kconvert "github.com/robinhoo1973/go-kindle/convert"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/go-state"
)

// FatName mirrors the library's FAT-safe file name helper.
func FatName(title string) string { return kconvert.FatName(title) }

// ConvertBook converts the generated EPUB to AZW3/KF8.
func ConvertBook(ctx context.Context, b *model.Book) error {
	return kconvert.ConvertEPUB(ctx, b.EPUBPath, b.Staged, b.Title, b.Author)
}

// CopyBookToShelf atomically copies the staged AZW3 to the Kindle documents
// directory and records the resulting shelf path.
func CopyBookToShelf(b *model.Book, root string) error {
	shelf, err := kconvert.CopyToShelf(b.Staged, root, b.Title)
	if err != nil {
		return err
	}
	b.Shelf = shelf
	return nil
}

// RecordState mirrors record_state.
func RecordState(b *model.Book, stateData map[string]any) error {
	books, _ := stateData["books"].(map[string]any)
	if books == nil {
		books = map[string]any{}
		stateData["books"] = books
	}
	var epubSize, epubMtime any
	if b.EPUBPath != "" {
		if info, err := os.Stat(b.EPUBPath); err == nil {
			epubSize = info.Size()
			epubMtime = info.ModTime().Unix()
		}
	}
	var azw3Size, shelfSize any
	if info, err := os.Stat(b.Staged); err == nil {
		azw3Size = info.Size()
	}
	if b.Shelf != "" {
		if info, err := os.Stat(b.Shelf); err == nil {
			shelfSize = info.Size()
		}
	}
	books[b.BookID] = map[string]any{
		"title": b.Title, "author": b.Author,
		"epub_size": epubSize, "epub_mtime": epubMtime,
		"azw3_size": azw3Size, "shelf_size": shelfSize,
		"copied_at": time.Now().Unix(),
	}
	return nil
}

// SaveState is a thin wrapper for callers that own the state file path.
func SaveState(path string, data map[string]any) error { return state.Save(path, data) }

// ConvertAndCopy mirrors convert_and_copy. The caller may precompute stale.
func ConvertAndCopy(ctx context.Context, b *model.Book, root string, stateData map[string]any) error {
	if b.Status == "已入书架" && !b.Stale {
		return nil
	}
	// A zero-byte staged file is an interrupted conversion, not a cache hit:
	// re-convert it instead of copying an empty AZW3 to the Kindle.
	if info, err := os.Stat(b.Staged); err != nil || b.Stale || info.IsDir() || info.Size() == 0 {
		if err := ConvertBook(ctx, b); err != nil {
			return err
		}
	}
	if err := CopyBookToShelf(b, root); err != nil {
		return err
	}
	return RecordState(b, stateData)
}

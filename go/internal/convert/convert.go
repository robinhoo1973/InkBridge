package convert

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	kf8 "github.com/robinhoo1973/go-azw3/azw3"
	kf8epub "github.com/robinhoo1973/go-azw3/epub"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
)

var unsafeNameRE = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// FatName mirrors fat_name.
func FatName(title string) string {
	name := strings.TrimRight(unsafeNameRE.ReplaceAllString(title, "_"), ". ")
	if name == "" {
		return "untitled"
	}
	return name
}

// ConvertBook converts the generated EPUB to AZW3/KF8 with the pure-Go
// go-azw3 library. It writes a temporary file and only replaces the staged
// file after a successful conversion.
func ConvertBook(ctx context.Context, b *model.Book) error {
	if b.EPUBPath == "" {
		return fmt.Errorf("没有可转换的 EPUB: %s", b.Title)
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := runCtx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.Staged), 0o755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(b.Staged), ".inkbridge-*.tmp.azw3")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// kf8.Write creates the file itself; the unique name is already reserved
	// against a concurrent conversion of the same book.
	if err := os.Remove(tmp); err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	book, err := kf8epub.Read(b.EPUBPath)
	if err != nil {
		return fmt.Errorf("读取 EPUB 失败: %s: %w", b.Title, err)
	}
	warnings, err := kf8.Write(book, tmp, kf8.Options{
		Title: b.Title, Author: b.Author, DocType: "EBOK", Context: runCtx,
	})
	if err != nil {
		_ = os.Remove(tmp)
		if runCtx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("转换超时（30 分钟）: %s", b.Title)
		}
		if runCtx.Err() != nil {
			return runCtx.Err()
		}
		return fmt.Errorf("转换失败: %s: %w", b.Title, err)
	}
	if len(warnings) > 0 {
		fmt.Fprintf(os.Stderr, "AZW3 警告 %s:\n%s\n", b.Title, strings.Join(warnings, "\n"))
	}
	if err := runCtx.Err(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	info, statErr := os.Stat(tmp)
	if statErr != nil || info.Size() < 68 {
		_ = os.Remove(tmp)
		return fmt.Errorf("转换失败，输出为空: %s", b.Title)
	}
	head := make([]byte, 68)
	f, err := os.Open(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_, readErr := io.ReadFull(f, head)
	_ = f.Close()
	if readErr != nil || !bytes.Contains(head, []byte("BOOKMOBI")) {
		_ = os.Remove(tmp)
		return fmt.Errorf("转换失败，AZW3 文件头无效: %s", b.Title)
	}
	return os.Rename(tmp, b.Staged)
}

// CopyBookToShelf mirrors copy_book_to_shelf with atomic .part replacement.
func CopyBookToShelf(b *model.Book, root string) error {
	docs := filepath.Join(root, "documents")
	if info, err := os.Stat(docs); err != nil || !info.IsDir() {
		return fmt.Errorf("Kindle documents 目录不存在: %s", docs)
	}
	target := filepath.Join(docs, FatName(b.Title)+".azw3")
	// A fixed ".part" name let two conversions (or a retry racing the old
	// process) write the same bytes into each other. Reserve a unique name.
	tmpFile, err := os.CreateTemp(docs, ".inkbridge-*.part")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	in, err := os.Open(b.Staged)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	si, err := in.Stat()
	if err != nil {
		_ = in.Close()
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	// Copy through the already-open O_EXCL handle: closing and reopening the
	// unique name would reintroduce the race the reservation removed.
	_, copyErr := io.Copy(tmpFile, in)
	_ = in.Close()
	if copyErr == nil {
		copyErr = tmpFile.Sync()
	}
	if closeErr := tmpFile.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	di, err := os.Stat(tmp)
	if err != nil || di.Size() != si.Size() {
		_ = os.Remove(tmp)
		return fmt.Errorf("复制校验失败: %s", target)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	b.Shelf = target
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

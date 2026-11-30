package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
)

var unsafeNameRE = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// FatName mirrors Python fat_name.
func FatName(title string) string {
	name := strings.TrimRight(unsafeNameRE.ReplaceAllString(title, "_"), ". ")
	if name == "" {
		return "untitled"
	}
	return name
}

// FindEbookConvert mirrors find_ebook_convert.
func FindEbookConvert() string {
	for _, name := range []string{"ebook-convert", "ebook-convert.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		for _, cand := range []string{
			"/Applications/calibre.app/Contents/MacOS/ebook-convert",
			filepath.Join(home, "Applications", "calibre.app", "Contents", "MacOS", "ebook-convert"),
		} {
			if _, err := os.Stat(cand); err == nil {
				return cand
			}
		}
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if base := os.Getenv(env); base != "" {
				cand := filepath.Join(base, "Calibre2", "ebook-convert.exe")
				if _, err := os.Stat(cand); err == nil {
					return cand
				}
			}
		}
	}
	return ""
}

// ConvertBook mirrors convert_book. It writes a temporary AZW3 and only
// replaces the staged file after a successful conversion.
func ConvertBook(ctx context.Context, b *model.Book) error {
	if b.EPUBPath == "" {
		return fmt.Errorf("没有可转换的 EPUB: %s", b.Title)
	}
	if err := os.MkdirAll(filepath.Dir(b.Staged), 0o755); err != nil {
		return err
	}
	converter := FindEbookConvert()
	if converter == "" {
		return fmt.Errorf("未找到 ebook-convert（请安装 Calibre 并加入 PATH）")
	}
	tmp := strings.TrimSuffix(b.Staged, filepath.Ext(b.Staged)) + ".tmp.azw3"
	logPath := strings.TrimSuffix(tmp, filepath.Ext(tmp)) + ".log"
	_ = os.Remove(tmp)
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	args := []string{converter, b.EPUBPath, tmp, "--output-profile", "kindle_pw3"}
	cmd := exec.CommandContext(runCtx, args[0], args[1:]...)
	var output []byte
	output, err := cmd.CombinedOutput()
	_ = os.WriteFile(logPath, output, 0o644)
	defer os.Remove(logPath)
	if runCtx.Err() != nil {
		_ = os.Remove(tmp)
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("转换超时（30 分钟）: %s", b.Title)
		}
		return runCtx.Err()
	}
	if err != nil {
		_ = os.Remove(tmp)
		tail := string(output)
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		return fmt.Errorf("转换失败: %s\n%s", b.Title, strings.TrimSpace(tail))
	}
	info, statErr := os.Stat(tmp)
	if statErr != nil || info.Size() == 0 {
		_ = os.Remove(tmp)
		return fmt.Errorf("转换失败，输出为空: %s", b.Title)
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
	tmp := target + ".part"
	if err := copyFile(b.Staged, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	b.Shelf = target
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	si, err := os.Stat(src)
	if err != nil {
		return err
	}
	di, err := os.Stat(dst)
	if err != nil || di.Size() != si.Size() {
		return fmt.Errorf("复制校验失败: %s", dst)
	}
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
	if _, err := os.Stat(b.Staged); err != nil || b.Stale {
		if err := ConvertBook(ctx, b); err != nil {
			return err
		}
	}
	if err := CopyBookToShelf(b, root); err != nil {
		return err
	}
	return RecordState(b, stateData)
}

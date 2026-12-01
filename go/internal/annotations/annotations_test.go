package annotations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type fakeFetcher struct {
	bookmarks []weread.Bookmark
	reviews   []weread.Review
}

func (f fakeFetcher) Bookmarks(string) ([]weread.Bookmark, error) { return f.bookmarks, nil }
func (f fakeFetcher) Reviews(string) ([]weread.Review, error)     { return f.reviews, nil }

func TestPullMergesBookmarkAndReview(t *testing.T) {
	f := fakeFetcher{
		bookmarks: []weread.Bookmark{
			{BookmarkID: "bm1", ChapterUID: 1, ChapterTitle: "第一章", Range: "10-20", MarkText: "三代以上，人人皆知天文。"},
			{BookmarkID: "bm2", ChapterUID: 2, ChapterTitle: "第二章", Range: "3-8", MarkText: "七月流火。"},
		},
		reviews: []weread.Review{
			{ReviewID: "rv1", ChapterUID: 1, ChapterTitle: "第一章", Range: "10-20", Abstract: "三代以上，人人皆知天文。", Content: "天文与统治合法性有关。"},
		},
	}
	anns, err := Pull(f, "b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(anns) != 2 {
		t.Fatalf("annotations = %d, want 2", len(anns))
	}
	if !anns[0].IsMine || !anns[1].IsMine {
		t.Fatalf("pulled notes must be marked mine: %#v", anns)
	}
	if anns[0].Note != "天文与统治合法性有关。" || anns[0].Kind != "note" {
		t.Fatalf("merged annotation = %#v", anns[0])
	}
	if anns[1].ChapterTitle != "第二章" || anns[1].Text != "七月流火。" {
		t.Fatalf("second annotation = %#v", anns[1])
	}
}

func TestSaveLoadExport(t *testing.T) {
	dir := t.TempDir()
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者"}
	anns := []model.Annotation{{Key: "w:b1:1:1-2", BookID: "b1", Source: "weread", ChapterTitle: "第一章", Text: "划线", Note: "批注"}}
	if err := Save(dir, b.BookID, anns); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir, b.BookID)
	if err != nil || len(loaded) != 1 || loaded[0].Note != "批注" {
		t.Fatalf("loaded = %#v, %v", loaded, err)
	}
	out, err := Export(filepath.Join(dir, "notes"), b, loaded)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "weread-notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "划线") || !strings.Contains(string(data), "批注") {
		t.Fatalf("markdown = %s", data)
	}
	if _, err := os.Stat(filepath.Join(out, "weread-notes.json")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	anns, err := Load(t.TempDir(), "missing")
	if err != nil || len(anns) != 0 {
		t.Fatalf("anns = %#v, err = %v", anns, err)
	}
}

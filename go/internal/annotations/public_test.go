package annotations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type fakePublicFetcher struct {
	marks    []weread.PublicHighlight
	chapters map[int]string
	thoughts []weread.PublicReview
	reviews  []weread.PublicReview
}

func (f fakePublicFetcher) BestBookmarks(string) ([]weread.PublicHighlight, map[int]string, error) {
	return f.marks, f.chapters, nil
}
func (f fakePublicFetcher) ReadReviews(string, []weread.PublicHighlight) ([]weread.PublicReview, error) {
	return f.thoughts, nil
}
func (f fakePublicFetcher) PublicReviews(string) ([]weread.PublicReview, error) {
	return f.reviews, nil
}

func TestPullPublicMarksAndExcludesSelf(t *testing.T) {
	f := fakePublicFetcher{
		marks: []weread.PublicHighlight{{
			BookmarkID: "bm1", ChapterUID: 1, Range: "10-20",
			MarkText: "热门划线", TotalCount: 42,
		}},
		chapters: map[int]string{1: "第一章"},
		thoughts: []weread.PublicReview{{
			ReviewID: "th1", Kind: "thought", ChapterUID: 1, Range: "10-20",
			Abstract: "热门划线", Content: "书友想法", Author: "李四",
		}},
		reviews: []weread.PublicReview{
			{ReviewID: "rv1", Kind: "review", Content: "书友书评", Author: "张三", Likes: 7},
			{ReviewID: "rv2", Kind: "review", Content: "我自己的书评", Self: true},
		},
	}
	anns, err := PullPublic(f, "b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(anns) != 3 {
		t.Fatalf("annotations = %d, want 3: %#v", len(anns), anns)
	}
	for _, a := range anns {
		if a.IsMine || !a.IsPublic() || a.Visibility != "public" || a.Uploadable() {
			t.Fatalf("public annotation leaked into mine/upload: %#v", a)
		}
	}
	if anns[0].SourceKind != "bestbookmark" || anns[0].Users != 42 || anns[0].ChapterTitle != "第一章" {
		t.Fatalf("highlight = %#v", anns[0])
	}
	if anns[1].SourceKind != "thought" || anns[1].Note != "书友想法" || anns[1].Author != "李四" {
		t.Fatalf("thought = %#v", anns[1])
	}
	if anns[2].SourceKind != "review" || anns[2].Note != "书友书评" || anns[2].Likes != 7 {
		t.Fatalf("review = %#v", anns[2])
	}
	if got := Uploadable(anns); len(got) != 0 {
		t.Fatalf("uploadable public rows = %#v", got)
	}
}

func TestPublicCacheAndExport(t *testing.T) {
	dir := t.TempDir()
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者"}
	anns := []model.Annotation{{
		Key: "pub:b1:review:rv1", BookID: "b1", Source: "weread", Kind: "review",
		ChapterTitle: "第一章", Note: "书友书评", Author: "张三",
		Visibility: "public", SourceKind: "review", IsMine: false,
	}}
	if err := SavePublic(dir, b.BookID, anns); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPublic(dir, b.BookID)
	if err != nil || len(loaded) != 1 || loaded[0].Author != "张三" {
		t.Fatalf("loaded = %#v, %v", loaded, err)
	}
	out, err := ExportPublic(filepath.Join(dir, "notes"), b, loaded)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "weread-public-notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"书友公开内容", "张三", "书友书评", "不会上传"} {
		if !strings.Contains(text, want) {
			t.Fatalf("public markdown missing %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "weread-public-notes.json")); err != nil {
		t.Fatal(err)
	}
}

func TestPublicCacheMissingIsEmpty(t *testing.T) {
	anns, err := LoadPublic(t.TempDir(), "missing")
	if err != nil || len(anns) != 0 {
		t.Fatalf("anns = %#v, err = %v", anns, err)
	}
}

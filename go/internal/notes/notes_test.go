package notes

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/go-epub"
)

func writeEPUB(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	files := map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>`,
		"OEBPS/content.opf":      `<package><manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="c1" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`,
		"OEBPS/toc.ncx":          `<ncx><navMap><navPoint><navLabel><text>第一章</text></navLabel><content src="a.xhtml"/></navPoint></navMap></ncx>`,
		"OEBPS/a.xhtml":          `<html><body>alpha text here</body></html>`,
	}
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractWrite(t *testing.T) {
	dir := t.TempDir()
	epubPath := filepath.Join(dir, "book.epub")
	writeEPUB(t, epubPath)
	loc := 10
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者", EPUBPath: epubPath, CacheDir: dir}
	b.NewNotes = []*model.Clipping{{ClipTitle: "书名", ClipAuthor: "作者", Kind: "highlight", Location: &loc, Text: "alpha text here"}}
	recs := Extract(b)
	if len(recs) != 1 || !recs[0].Matched || recs[0].ChapterTitle != "第一章" {
		t.Fatalf("records = %#v", recs)
	}
	outDir, err := WriteFiles(filepath.Join(dir, "notes"), b, recs)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kindle-notes.json", "kindle-notes.md"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("missing %s", name)
		}
	}
}

func TestFilterNotInCloud(t *testing.T) {
	cloud := []model.Annotation{
		{Text: "已有 划线", IsMine: true},
		{Text: "有批注", Note: "同一条想法", IsMine: true},
		{Text: "书友内容", Visibility: "public"},
	}
	records := []Record{
		{Text: "已有划线"},
		{Text: "有批注", Note: "同一条想法"},
		{Text: "有批注", Note: "不同的想法"},
		{Text: "书友内容"},
	}
	got, present := FilterNotInCloud(records, cloud)
	if len(got) != 2 || got[0].Note != "不同的想法" || got[1].Text != "书友内容" {
		t.Fatalf("filtered = %#v", got)
	}
	if len(present) != 2 || present[0].Text != "已有划线" || present[1].Note != "同一条想法" {
		t.Fatalf("present = %#v", present)
	}
}

func TestFilterNotInCloudScopesTextByChapter(t *testing.T) {
	cloud := []model.Annotation{
		{Text: "同名 划线", ChapterTitle: "第一章", IsMine: true},
	}
	records := []Record{
		{Text: "同名划线", ChapterTitle: "第一章"},
		{Text: "同名划线", ChapterTitle: "第二章"},
		{Text: "同名划线"},
	}
	got, present := FilterNotInCloud(records, cloud)
	if len(got) != 1 || got[0].ChapterTitle != "第二章" {
		t.Fatalf("filtered = %#v", got)
	}
	if len(present) != 2 {
		t.Fatalf("present = %#v", present)
	}
}

func TestExtractUsesSavedIndexWithoutEPUB(t *testing.T) {
	dir := t.TempDir()
	epubPath := filepath.Join(dir, "book.epub")
	writeEPUB(t, epubPath)
	idx, err := epub.Load(epubPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := epub.SaveIndex(filepath.Join(dir, "epub-index.json"), idx); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(epubPath)
	b := &model.Book{BookID: "b1", Title: "书名", Author: "作者", CacheDir: dir}
	b.NewNotes = []*model.Clipping{{ClipTitle: "书名", ClipAuthor: "作者", Kind: "highlight", Text: "alpha text here"}}
	recs := Extract(b)
	if len(recs) != 1 || !recs[0].Matched || recs[0].ChapterTitle != "第一章" {
		t.Fatalf("records = %#v", recs)
	}
}

func TestRecordsFromAnnotationsAndDedup(t *testing.T) {
	anns := []model.Annotation{
		{Key: "w:1", Text: "划线", Note: "批注", ChapterTitle: "第一章", IsMine: true},
		{Key: "pub:1", Text: "书友", Visibility: "public"},
	}
	recs := RecordsFromAnnotations(anns)
	if len(recs) != 1 || recs[0].Key != "w:1" || !recs[0].Matched {
		t.Fatalf("records = %#v", recs)
	}
	dup := Dedup(append(recs, recs...))
	if len(dup) != 1 {
		t.Fatalf("dedup = %#v", dup)
	}
}

package notes

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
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

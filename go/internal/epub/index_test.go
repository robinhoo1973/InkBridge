package epub

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeTestEPUB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.epub")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	files := map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>`,
		"OEBPS/content.opf": `<package><manifest>
			<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
			<item id="c1" href="a.xhtml" media-type="application/xhtml+xml"/>
			<item id="c2" href="b.xhtml" media-type="application/xhtml+xml"/>
		</manifest><spine><itemref idref="c1"/><itemref idref="c2"/></spine></package>`,
		"OEBPS/toc.ncx": `<ncx><navMap>
			<navPoint><navLabel><text>第一章</text></navLabel><content src="a.xhtml"/>
				<navPoint><navLabel><text>第一节</text></navLabel><content src="b.xhtml"/></navPoint>
			</navPoint></navMap></ncx>`,
		"OEBPS/a.xhtml": `<html><head><title>ignored</title><script>bad()</script><style>x{}</style></head><body>alpha &amp; text here</body></html>`,
		"OEBPS/b.xhtml": `<html><body>beta text here</body></html>`,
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
	return path
}

func TestEpubIndex(t *testing.T) {
	idx, err := Load(writeTestEPUB(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Chapters) != 2 {
		t.Fatalf("chapters = %d", len(idx.Chapters))
	}
	if idx.Chapters[0].Title != "第一章" || idx.Chapters[1].Title != "第一节" {
		t.Fatalf("titles = %#v", []string{idx.Chapters[0].Title, idx.Chapters[1].Title})
	}
	if idx.Chapters[0].Text != "alpha & text here" {
		t.Fatalf("text = %q", idx.Chapters[0].Text)
	}
	ch, unique := idx.FindText("beta text here")
	if ch == nil || !unique || ch.Title != "第一节" {
		t.Fatalf("FindText = %#v, %v", ch, unique)
	}
}

func TestIndexRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.json")
	idx := &Index{Chapters: []Chapter{{Title: "第一章", Href: "a.xhtml", Text: "alpha text here"}}}
	if err := SaveIndex(path, idx); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	if ch, unique := loaded.FindText("alpha text"); ch == nil || !unique {
		t.Fatalf("loaded chapter = %#v, unique=%v", ch, unique)
	}
}

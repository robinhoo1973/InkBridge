package epub

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestAddNotesAppendixReproducible(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	entries := map[string][]byte{
		"mimetype":               []byte("application/epub+zip"),
		"META-INF/container.xml": []byte(`<?xml version="1.0"?><container version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"OEBPS/content.opf":      []byte(`<?xml version="1.0"?><package version="3.0"><metadata/><manifest><item id="ch" href="Text/ch.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`),
		"OEBPS/nav.xhtml":        []byte(`<html><body><nav epub:type="toc"><ol><li><a href="Text/ch.xhtml">正文</a></li></ol></nav></body></html>`),
		"OEBPS/Text/ch.xhtml":    []byte(`<html><body>划线甲正文</body></html>`),
	}
	if err := writeZipEntries(base, entries); err != nil {
		t.Fatal(err)
	}
	mine := []model.Annotation{{ChapterTitle: "第一章", Text: "划线甲", Note: "我的批注"}}
	public := []model.Annotation{{Visibility: "public", SourceKind: "review", Author: "张三", Note: "书友书评", Text: "划线"}}
	build := func(name string) []byte {
		out := filepath.Join(dir, name)
		if err := AddNotesAppendix(base, out, "b1", "书名", "作者", mine, public); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if first, second := build("first.epub"), build("second.epub"); !bytes.Equal(first, second) {
		t.Fatalf("identical notes produced different full EPUB bytes (%d vs %d)", len(first), len(second))
	}
}

func TestAddNotesAppendix(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	out := filepath.Join(dir, "out.epub")
	entries := map[string][]byte{
		"mimetype":               []byte("application/epub+zip"),
		"META-INF/container.xml": []byte(`<?xml version="1.0"?><container version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"OEBPS/content.opf":      []byte(`<?xml version="1.0"?><package version="3.0"><metadata/><manifest><item id="ch" href="Text/ch.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`),
		"OEBPS/nav.xhtml":        []byte(`<html><body><nav epub:type="toc"><ol><li><a href="Text/ch.xhtml">正文</a></li></ol></nav></body></html>`),
		"OEBPS/Text/ch.xhtml":    []byte(`<html><body>划线甲正文</body></html>`),
	}
	if err := writeZipEntries(base, entries); err != nil {
		t.Fatal(err)
	}
	mine := []model.Annotation{{ChapterTitle: "第一章", Text: "划线甲", Note: "我的批注"}}
	public := []model.Annotation{{Visibility: "public", SourceKind: "review", Author: "张三", Note: "书友书评", Text: "划线"}}
	if err := AddNotesAppendix(base, out, "b1", "书名", "作者", mine, public); err != nil {
		t.Fatal(err)
	}
	got := readAppendixEntries(t, out)
	for _, name := range []string{"OEBPS/Text/inkbridge-notes-0001.xhtml", "OEBPS/Text/inkbridge-notes-public.xhtml"} {
		if !strings.Contains(got[name], "划线甲") && !strings.Contains(got[name], "书友书评") {
			t.Fatalf("%s missing notes: %s", name, got[name])
		}
	}
	if !strings.Contains(got["OEBPS/content.opf"], "inkbridge-notes-0001.xhtml") ||
		!strings.Contains(got["OEBPS/content.opf"], "inkbridge-notes-css") {
		t.Fatalf("opf missing appendix: %s", got["OEBPS/content.opf"])
	}
	if !strings.Contains(got["OEBPS/nav.xhtml"], "inkbridge-notes-0001.xhtml") {
		t.Fatalf("nav missing appendix: %s", got["OEBPS/nav.xhtml"])
	}
	chapter := got["OEBPS/Text/ch.xhtml"]
	if !strings.Contains(chapter, "[注]") ||
		!strings.Contains(chapter, "inkbridge-notes-0001.xhtml#inknote-0001") {
		t.Fatalf("inline marker missing: %s", chapter)
	}
	if strings.Contains(chapter, "inkbridge-notes-public.xhtml#") {
		t.Fatalf("public review should stay appendix-only: %s", chapter)
	}
	if n := strings.Count(chapter, "[注]"); n != 1 {
		t.Fatalf("want 1 my-note marker, got %d: %s", n, chapter)
	}
}

func TestAddNotesAppendixPublicMarker(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	out := filepath.Join(dir, "out.epub")
	writeAppendixBase(t, base, `<p>公开划线内容甲</p>`)
	public := []model.Annotation{{
		Key: "pub:b1:best:1", Visibility: "public", SourceKind: "bestbookmark",
		Kind: "highlight", ChapterTitle: "第一章", Text: "公开划线内容甲", Users: 7,
	}}
	if err := AddNotesAppendix(base, out, "b1", "书名", "作者", nil, public); err != nil {
		t.Fatal(err)
	}
	got := readAppendixEntries(t, out)
	const publicPage = "OEBPS/Text/inkbridge-notes-public.xhtml"
	if !strings.Contains(got[publicPage], `id="inkpub-0001"`) {
		t.Fatalf("public page missing anchor: %s", got[publicPage])
	}
	if !strings.Contains(got[publicPage], "公开划线内容甲") {
		t.Fatalf("public page missing highlight: %s", got[publicPage])
	}
	if !strings.Contains(got[publicPage], `href="../Styles/inkbridge-notes.css"`) {
		t.Fatalf("public page missing appendix stylesheet: %s", got[publicPage])
	}
	const wantMarker = `公开划线内容甲<sup class="qqreader-footnote-ref"><a href="inkbridge-notes-public.xhtml#inkpub-0001">[注]</a></sup>`
	if chapter := got["OEBPS/Text/ch.xhtml"]; !strings.Contains(chapter, wantMarker) {
		t.Fatalf("public inline marker missing: %s", chapter)
	}
	if !strings.Contains(got["OEBPS/content.opf"], "inkbridge-notes-public.xhtml") ||
		!strings.Contains(got["OEBPS/nav.xhtml"], "inkbridge-notes-public.xhtml") {
		t.Fatalf("public appendix not registered: opf=%s nav=%s", got["OEBPS/content.opf"], got["OEBPS/nav.xhtml"])
	}
}

func TestAddNotesAppendixPublicFallback(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	out := filepath.Join(dir, "out.epub")
	writeAppendixBase(t, base, `<p>正文只有这一句话</p>`)
	public := []model.Annotation{
		{Key: "pub:b1:best:2", Visibility: "public", SourceKind: "bestbookmark", ChapterTitle: "第一章", Text: "正文没有的划线"},
		{Key: "pub:b1:thought:1", Visibility: "public", SourceKind: "thought", ChapterTitle: "第一章", Text: "正文没有的想法", Note: "书友想法内容", Author: "李四"},
		{Key: "pub:b1:review:1", Visibility: "public", SourceKind: "review", Kind: "review", Note: "书友书评内容", Author: "王五"},
	}
	if err := AddNotesAppendix(base, out, "b1", "书名", "作者", nil, public); err != nil {
		t.Fatal(err)
	}
	got := readAppendixEntries(t, out)
	publicPage := got["OEBPS/Text/inkbridge-notes-public.xhtml"]
	for _, want := range []string{"正文没有的划线", "书友想法内容", "书友书评内容"} {
		if !strings.Contains(publicPage, want) {
			t.Fatalf("public appendix missing %q: %s", want, publicPage)
		}
	}
	// Only the popular highlight is anchorable; thoughts and reviews are not.
	if n := strings.Count(publicPage, `id="inkpub-`); n != 1 {
		t.Fatalf("want 1 public anchor, got %d: %s", n, publicPage)
	}
	chapter := got["OEBPS/Text/ch.xhtml"]
	if strings.Contains(chapter, "[注]") || strings.Contains(chapter, "inkbridge-notes-public.xhtml#") {
		t.Fatalf("unmatched public content should stay appendix-only: %s", chapter)
	}
	if !strings.Contains(got["OEBPS/content.opf"], "inkbridge-notes-public.xhtml") {
		t.Fatalf("public appendix not registered: %s", got["OEBPS/content.opf"])
	}
}

func TestAddNotesAppendixMineAndPublicMarkers(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	out := filepath.Join(dir, "out.epub")
	writeAppendixBase(t, base, `<p>我的划线甲</p><p>公开划线乙</p>`)
	mine := []model.Annotation{{
		Key: "mine:1", ChapterTitle: "第一章", Text: "我的划线甲", Note: "我的批注",
	}}
	public := []model.Annotation{{
		Key: "pub:b1:best:1", Visibility: "public", SourceKind: "bestbookmark",
		Kind: "highlight", ChapterTitle: "第一章", Text: "公开划线乙",
	}}
	if err := AddNotesAppendix(base, out, "b1", "书名", "作者", mine, public); err != nil {
		t.Fatal(err)
	}
	chapter := readAppendixEntries(t, out)["OEBPS/Text/ch.xhtml"]
	for _, want := range []string{
		`我的划线甲<sup class="qqreader-footnote-ref"><a href="inkbridge-notes-0001.xhtml#inknote-0001">[注]</a></sup>`,
		`公开划线乙<sup class="qqreader-footnote-ref"><a href="inkbridge-notes-public.xhtml#inkpub-0001">[注]</a></sup>`,
	} {
		if !strings.Contains(chapter, want) {
			t.Fatalf("chapter missing marker %q: %s", want, chapter)
		}
	}
	if n := strings.Count(chapter, "[注]"); n != 2 {
		t.Fatalf("want 2 inline markers, got %d: %s", n, chapter)
	}
}

func TestAddNotesAppendixNoNotesCopies(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.epub")
	out := filepath.Join(dir, "out.epub")
	entries := map[string][]byte{
		"mimetype":          []byte("application/epub+zip"),
		"OEBPS/content.opf": []byte(`<package><manifest></manifest><spine></spine></package>`),
	}
	if err := writeZipEntries(base, entries); err != nil {
		t.Fatal(err)
	}
	if err := AddNotesAppendix(base, out, "b1", "书名", "作者", nil, nil); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(base)
	b, _ := os.ReadFile(out)
	if !bytes.Equal(a, b) {
		t.Fatal("empty appendix changed the base EPUB")
	}
}

func writeAppendixBase(t *testing.T, path, chapterBody string) {
	t.Helper()
	entries := map[string][]byte{
		"mimetype":               []byte("application/epub+zip"),
		"META-INF/container.xml": []byte(`<?xml version="1.0"?><container version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`),
		"OEBPS/content.opf":      []byte(`<?xml version="1.0"?><package version="3.0"><metadata/><manifest><item id="ch" href="Text/ch.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="ch"/></spine></package>`),
		"OEBPS/nav.xhtml":        []byte(`<html><body><nav epub:type="toc"><ol><li><a href="Text/ch.xhtml">正文</a></li></ol></nav></body></html>`),
		"OEBPS/Text/ch.xhtml":    []byte(`<html><head><title>第一章</title></head><body>` + chapterBody + `</body></html>`),
	}
	if err := writeZipEntries(path, entries); err != nil {
		t.Fatal(err)
	}
}

func readAppendixEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name] = string(b)
	}
	return got
}

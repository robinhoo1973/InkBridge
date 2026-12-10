package convert

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

const testOPF = `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="uid">test-001</dc:identifier>
    <dc:title>测试书</dc:title>
    <dc:creator>作者</dc:creator>
    <dc:language>zh-CN</dc:language>
  </metadata>
  <manifest>
    <item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="ch1"/>
  </spine>
</package>`

func writeTestEPUB(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	add("mimetype", "application/epub+zip")
	add("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="EPUB/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)
	add("EPUB/content.opf", testOPF)
	add("EPUB/ch1.xhtml", `<html><head><title>c1</title></head><body><p>测试内容</p></body></html>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "book.epub")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConvertCopyState(t *testing.T) {
	dir := t.TempDir()
	epub := writeTestEPUB(t)
	staged := filepath.Join(dir, "stage", "book.azw3")
	b := &model.Book{BookID: "b1", Title: "测试书", Author: "作者", EPUBPath: epub, Staged: staged, Status: "待转换"}
	if err := ConvertBook(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 68 || !bytes.Contains(data[:68], []byte("BOOKMOBI")) {
		t.Fatalf("staged is not a PalmDB/MOBI file: %d bytes", len(data))
	}
	root := filepath.Join(dir, "kindle")
	if err := os.MkdirAll(filepath.Join(root, "documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CopyBookToShelf(b, root); err != nil {
		t.Fatal(err)
	}
	if b.Shelf != filepath.Join(root, "documents", "测试书.azw3") {
		t.Fatalf("shelf = %s", b.Shelf)
	}
	if _, err := os.Stat(b.Shelf + ".part"); !os.IsNotExist(err) {
		t.Fatalf("part file left behind")
	}
	if leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(b.Shelf), ".inkbridge-*.part")); err != nil || len(leftovers) != 0 {
		t.Fatalf("O_EXCL temp left behind: %v err=%v", leftovers, err)
	}
	stateData := map[string]any{}
	if err := RecordState(b, stateData); err != nil {
		t.Fatal(err)
	}
	books := stateData["books"].(map[string]any)
	if books["b1"] == nil {
		t.Fatalf("state = %#v", stateData)
	}
}

func TestFatName(t *testing.T) {
	if got, want := FatName(`a/b:c*?`), "a_b_c__"; got != want {
		t.Fatalf("FatName = %q, want %q", got, want)
	}
	if got := FatName("..."); got != "untitled" {
		t.Fatalf("FatName empty = %q", got)
	}
}

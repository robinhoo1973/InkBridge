package cli

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func makeEPUB(t *testing.T, path string) {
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

func TestRunNotesLocal(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()
	cache := filepath.Join(root, "koreader", "weread", "cache", "b1")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	epub := filepath.Join(cache, "书名 - full.epub")
	makeEPUB(t, epub)
	if err := os.WriteFile(filepath.Join(cache, "metadata.json"), []byte(`{"book_id":"b1","title":"书名","author":"作者","generator_version":2,"my_notes":0,"public_notes":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "书名.azw3"), []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	clips := "书名 (作者)\r\n- 您的位置 #10-12 | 添加于 2026-11-20\r\nalpha text here\r\n==========\r\n"
	if err := os.WriteFile(filepath.Join(docs, "My Clippings.txt"), []byte(clips), 0o644); err != nil {
		t.Fatal(err)
	}
	code := Run(Options{Notes: []string{"all"}, Root: root, StateDir: stateDir})
	if code != 0 {
		t.Fatalf("Run exit = %d", code)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "notes", "b1", "kindle-notes.md")); err != nil {
		t.Fatal(err)
	}
}

func TestNeedsKindleRootForMixedCommands(t *testing.T) {
	if needsKindleRoot(Options{PublicNotes: []string{"all"}}) {
		t.Fatal("public notes alone must run without Kindle")
	}
	if needsKindleRoot(Options{BookInfo: "1"}) {
		t.Fatal("book info alone must run without Kindle")
	}
	if !needsKindleRoot(Options{PublicNotes: []string{"all"}, Convert: []string{"pending"}}) {
		t.Fatal("mixed public notes + convert must require a Kindle root")
	}
	if !needsKindleRoot(Options{Progress: []string{"all"}}) {
		t.Fatal("progress sync must require a Kindle root")
	}
}

func TestTUILoginGateUsesActualSession(t *testing.T) {
	t.Setenv("INKBRIDGE_NO_AUTO_LOGIN", "")
	if tuiNeedsLogin(true) {
		t.Fatal("a valid session must skip QR")
	}
	if !tuiNeedsLogin(false) {
		t.Fatal("a missing session must show QR")
	}
	t.Setenv("INKBRIDGE_NO_AUTO_LOGIN", "1")
	if tuiNeedsLogin(false) || tuiNeedsLogin(true) {
		t.Fatal("explicit no-auto-login must suppress the gate")
	}
}

package epub

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestBuildNotesBook(t *testing.T) {
	out := filepath.Join(t.TempDir(), "notes.epub")
	anns := []model.Annotation{
		{ChapterTitle: "第一章", Text: "划线甲", Note: "批注甲"},
		{ChapterTitle: "第一章", Text: "划线乙"},
		{ChapterTitle: "第二章", Text: "划线丙", Note: "批注丙"},
	}
	if err := BuildNotesBook("b1", "书名", "作者", out, anns); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("output = %v, %v", info, err)
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if z.File[0].Name != "mimetype" || z.File[0].Method != zip.Store {
		t.Fatalf("first entry = %s method %d", z.File[0].Name, z.File[0].Method)
	}
	var text strings.Builder
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "OEBPS/Text/") {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			buf, _ := io.ReadAll(rc)
			_ = rc.Close()
			text.Write(buf)
		}
	}
	for _, want := range []string{"划线甲", "批注甲", "划线乙", "划线丙", "第一章", "第二章"} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("notes book missing %q: %s", want, text.String())
		}
	}
}

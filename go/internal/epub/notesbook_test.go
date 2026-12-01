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

func TestBuildNotesBookWithPublicAppendix(t *testing.T) {
	out := filepath.Join(t.TempDir(), "notes.epub")
	mine := []model.Annotation{{
		ChapterTitle: "第一章", Text: "我的划线", Note: "我的批注",
		IsMine: true, Visibility: "mine",
	}}
	public := []model.Annotation{
		{
			ChapterTitle: "第一章", Text: "热门划线", Users: 42,
			Visibility: "public", SourceKind: "bestbookmark", Kind: "highlight",
		},
		{
			ChapterTitle: "第一章", Text: "公开原文", Note: "书友想法",
			Author: "李四", Likes: 7, Visibility: "public", SourceKind: "thought", Kind: "note",
		},
		{
			Note: "书友书评", Author: "张三", Visibility: "public", SourceKind: "review", Kind: "review",
		},
	}
	if err := BuildNotesBookWithPublic("b1", "书名", "作者", out, mine, public); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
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
	for _, want := range []string{
		"书友公开内容", "热门划线", "42 人划线", "书友想法", "李四",
		"书友书评", "张三", "我的划线", "我的批注", "不会上传",
	} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("public appendix missing %q:\n%s", want, text.String())
		}
	}
}

func TestBuildNotesBookPublicOnly(t *testing.T) {
	out := filepath.Join(t.TempDir(), "notes.epub")
	public := []model.Annotation{{
		Note: "书友书评", Author: "张三", Visibility: "public", SourceKind: "review", Kind: "review",
	}}
	if err := BuildNotesBookWithPublic("b1", "书名", "作者", out, nil, public); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var text strings.Builder
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "OEBPS/Text/") {
			rc, _ := f.Open()
			buf, _ := io.ReadAll(rc)
			_ = rc.Close()
			text.Write(buf)
		}
	}
	if !strings.Contains(text.String(), "书友书评") {
		t.Fatalf("public-only notes book missing content: %s", text.String())
	}
}

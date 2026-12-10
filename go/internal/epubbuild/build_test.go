package epubbuild

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type fakeSource struct{}

func (fakeSource) Chapters(string) ([]map[string]any, error) {
	return []map[string]any{
		{"chapterUid": float64(1), "title": "第一章"},
		{"chapterUid": float64(2), "title": "第二章"},
	}, nil
}
func (fakeSource) ReaderState(string, any) (string, error) { return "ps", nil }
func (fakeSource) ReaderURL(string, any) string            { return "https://example.test/reader" }
func (fakeSource) DecodeShards(shards ...string) (string, error) {
	return weread.DecodeShards(shards...)
}
func (fakeSource) Asset(_, _ string) ([]byte, error) { return pngBytes(), nil }
func (fakeSource) Shard(_ string, _ any, _ string, endpoint string, _ bool) (string, error) {
	if endpoint == "e_0" {
		body := "XaGVsbG8="
		return strings.ToUpper(weread.MD5Hex(body)) + body, nil
	}
	return "", nil
}

type cancelSource struct{ fakeSource }

func (cancelSource) ShardContext(ctx context.Context, _ string, _ any, _, _ string, _ bool) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestFetchChapterUsesShardContextCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := fetchChapter(ctx, cancelSource{}, "b1", float64(1), "第一章", "ps", func(string, ...any) {})
	if err == nil {
		t.Fatal("canceled ShardContext did not fail the chapter")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("ShardContext cancellation took %s", elapsed)
	}
}

func pngBytes() []byte {
	// Minimal valid PNG header is enough for imageKind; the builder does not
	// decode the image.
	var b []byte
	b = append(b, 0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n')
	b = binary.BigEndian.AppendUint32(b, 0)
	return b
}

func TestBuildFromWeReadReproducible(t *testing.T) {
	dir := t.TempDir()
	build := func(name string) []byte {
		out := filepath.Join(dir, name)
		if err := BuildFromWeRead(fakeSource{}, "b1", "书名", "作者", out, Options{
			Context:  context.Background(),
			CoverURL: "https://res.weread.qq.com/cover.png",
			Logf:     func(string, ...any) {},
		}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first, second := build("first.epub"), build("second.epub")
	if !bytes.Equal(first, second) {
		t.Fatalf("identical inputs produced different EPUB bytes (%d vs %d)", len(first), len(second))
	}
}

func TestRewriteCSSImages(t *testing.T) {
	b := &chapterBuilder{images: map[string]string{"bq.jpg": "images/bq.jpg"}}
	got := rewriteCSSImages(`background:url(../Images/bq.jpg);mask:url(missing.png)`, b)
	if !strings.Contains(got, "url(../images/bq.jpg)") {
		t.Fatalf("known image not rewritten: %s", got)
	}
	if strings.Contains(got, "missing.png") {
		t.Fatalf("missing image left dangling: %s", got)
	}
}

func TestExpandFootnoteImages(t *testing.T) {
	in := `<html><body><p>柴桑翁<img ad�="柴桑翁：陶渊明，东晋诗人。" class="qqreader-f�otnote" src="../Images/note.png"/>《闲情赋》</p>
<l��k href="../Styles/stylesheets.css" rel="stylesheet"/>
</body></html>`
	out := expandFootnoteImages(in)
	for _, want := range []string{`[注]`, `id="fn1"`, `柴桑翁：陶渊明，东晋诗人。`, `class="footnotes"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("expanded footnote missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, "<img") {
		t.Fatalf("footnote image was not replaced: %s", out)
	}
	if strings.Contains(out, "stylesheets.css") {
		t.Fatalf("malformed stylesheet link was not removed: %s", out)
	}
}

func TestBuildFromWeRead(t *testing.T) {
	out := filepath.Join(t.TempDir(), "book.epub")
	covered := false
	err := BuildFromWeRead(fakeSource{}, "b1", "书名", "作者", out, Options{
		Context:  context.Background(),
		CoverURL: "https://res.weread.qq.com/cover.png",
		Logf:     func(string, ...any) {},
		OnCover:  func(ok bool) { covered = ok },
	})
	if !covered {
		t.Fatal("OnCover did not report the embedded cover")
	}
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	names := map[string]bool{}
	for i, f := range z.File {
		names[f.Name] = true
		if i == 0 && f.Name != "mimetype" {
			t.Fatalf("first zip entry = %s", f.Name)
		}
	}
	for _, want := range []string{"mimetype", "META-INF/container.xml", "OEBPS/content.opf", "OEBPS/nav.xhtml", "OEBPS/Text/chapter-0002.xhtml", "OEBPS/images/cover.png"} {
		if !names[want] {
			t.Fatalf("missing %s in %#v", want, names)
		}
	}
	// The cover image must be declared so go-azw3 can attach a thumbnail.
	for _, f := range z.File {
		if f.Name != "OEBPS/content.opf" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		if !strings.Contains(string(data), `name="cover" content="cover-image"`) ||
			!strings.Contains(string(data), `properties="cover-image"`) {
			t.Fatalf("cover metadata missing: %s", data)
		}
	}
	// mimetype must be stored without compression (EPUB requirement).
	if z.File[0].Method != zip.Store {
		t.Fatalf("mimetype method = %d", z.File[0].Method)
	}
	for _, f := range z.File {
		if f.Name != "OEBPS/content.opf" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !strings.Contains(string(data), `name="inkbridge-generator"`) {
			t.Fatalf("OPF missing generator marker: %s", data)
		}
	}
}

func TestRewriteAssetsMalformedURL(t *testing.T) {
	b := &chapterBuilder{images: map[string]string{}, used: map[string]bool{}}
	html := `<html><body><img src="https:/res.weread.qq.com/broken.jpg"/></body></html>`
	got := rewriteAssets(context.Background(), fakeSource{}, html, "", "", b, func(string, ...any) {})
	if strings.Contains(got, "https:/res.weread.qq.com") {
		t.Fatalf("malformed URL survived: %s", got)
	}
	if !strings.Contains(got, `../images/broken.png`) {
		t.Fatalf("malformed URL was not embedded: %s", got)
	}
}

func TestRewriteAssets(t *testing.T) {
	b := &chapterBuilder{images: map[string]string{}, used: map[string]bool{}}
	html := `<html><body><img src="https://cdn.example/x.png"/></body></html>`
	got := rewriteAssets(context.Background(), fakeSource{}, html, "", "", b, func(string, ...any) {})
	if !strings.Contains(got, `../images/x.png`) {
		t.Fatalf("rewritten = %s", got)
	}
	if len(b.files) != 1 {
		t.Fatalf("files = %d", len(b.files))
	}
}

type failingAssetSource struct{ fakeSource }

func (failingAssetSource) Asset(string, string) ([]byte, error) {
	return nil, errors.New("cover fetch failed")
}

func TestBuildFromWeReadReportsMissingCover(t *testing.T) {
	out := filepath.Join(t.TempDir(), "book.epub")
	covered := true
	err := BuildFromWeRead(failingAssetSource{}, "b1", "书名", "作者", out, Options{
		Context:  context.Background(),
		CoverURL: "https://res.weread.qq.com/cover.png",
		Logf:     func(string, ...any) {},
		OnCover:  func(ok bool) { covered = ok },
	})
	if err != nil {
		t.Fatal(err)
	}
	if covered {
		t.Fatal("OnCover reported a cover that failed to fetch")
	}
}

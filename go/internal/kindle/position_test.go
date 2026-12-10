package kindle

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/epub"
)

func TestReadKindlePosition(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.azw3")
	if err := os.WriteFile(book, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sdr := filepath.Join(dir, "book.sdr")
	if err := os.MkdirAll(sdr, 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.Write(krdsSignature)
	buf.WriteByte(2) // int64 header value
	binary.Write(&buf, binary.BigEndian, int64(1))
	buf.WriteByte(1) // int32 object count
	binary.Write(&buf, binary.BigEndian, int32(1))
	buf.WriteByte(0xFE)
	buf.WriteByte(0)
	binary.Write(&buf, binary.BigEndian, uint16(3))
	buf.WriteString("lpr")
	buf.WriteByte(1) // int32 version
	binary.Write(&buf, binary.BigEndian, int32(2))
	buf.WriteByte(3) // UTF position
	buf.WriteByte(0)
	binary.Write(&buf, binary.BigEndian, uint16(5))
	buf.WriteString("12345")
	buf.WriteByte(2) // int64 time
	binary.Write(&buf, binary.BigEndian, int64(1700000000000))
	buf.WriteByte(0xFF)
	if err := os.WriteFile(filepath.Join(sdr, "book.azw3f"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	pos, err := ReadKindlePosition(book)
	if err != nil {
		t.Fatal(err)
	}
	if pos != 12345 {
		t.Fatalf("position = %d", pos)
	}
}

func TestAZW3TextAndMap(t *testing.T) {
	chapters := []epub.Chapter{
		{Title: "第一章", Text: "第一章开头的正文内容，用来测试位置映射。"},
		{Title: "第二章", Text: "第二章的正文内容，也用来确认章节偏移。"},
	}
	var raw []byte
	raw = append(raw, []byte("<html><head><title>t</title></head><body><p>")...)
	raw = append(raw, []byte(chapters[0].Text)...)
	raw = append(raw, []byte("</p></body></html>")...)
	raw = append(raw, []byte("<html><head><title>t</title></head><body><p>")...)
	raw = append(raw, []byte(chapters[1].Text)...)
	raw = append(raw, []byte("</p></body></html>")...)
	pos := int64(bytes.Index(raw, []byte("正文内容")))
	m, err := MapKindlePosition(raw, pos, chapters)
	if err != nil {
		t.Fatal(err)
	}
	if m.ChapterIndex != 0 || m.Progress < 1 || m.Progress > 60 {
		t.Fatalf("mapped = %+v", m)
	}
	if m.Summary == "" {
		t.Fatal("empty summary")
	}

	// Wrap the text stream in a minimal uncompressed PDB.
	var azw bytes.Buffer
	header := make([]byte, 78)
	binary.BigEndian.PutUint16(header[76:], 3)
	azw.Write(header)
	offsets := make([]int, 4)
	offsets[0] = 78 + 3*8
	record0 := make([]byte, 16)
	binary.BigEndian.PutUint16(record0[0:], 1)
	binary.BigEndian.PutUint32(record0[4:], uint32(len(raw)))
	binary.BigEndian.PutUint16(record0[8:], 1)
	offsets[1] = offsets[0] + len(record0)
	offsets[2] = offsets[1] + len(raw)
	offsets[3] = offsets[2]
	for i := 0; i < 3; i++ {
		var b [8]byte
		binary.BigEndian.PutUint32(b[0:], uint32(offsets[i]))
		azw.Write(b[:])
	}
	azw.Write(record0)
	azw.Write(raw)
	path := filepath.Join(t.TempDir(), "book.azw3")
	if err := os.WriteFile(path, azw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := AZW3Text(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(text) != len(raw) {
		t.Fatalf("text len = %d, want %d", len(text), len(raw))
	}
}

func TestMapKindlePositionIgnoresInlineNoteMarkers(t *testing.T) {
	chapters := []epub.Chapter{
		{Title: "第一章", Text: "开头文字[注]继续的正文内容，用来验证偏移不包含标记。"},
	}
	raw := []byte("<html><head><title>t</title></head><body><p>开头文字<a href=\"#n1\">[注]</a>继续的正文内容，用来验证偏移不包含标记。</p></body></html>")
	pos := int64(bytes.Index(raw, []byte("继续的正文")))
	m, err := MapKindlePosition(raw, pos, chapters)
	if err != nil {
		t.Fatal(err)
	}
	stripped := "开头文字继续的正文内容，用来验证偏移不包含标记。"
	want := len([]rune(stripped[:strings.Index(stripped, "继续的正文")]))
	if m.ChapterOffset != want {
		t.Fatalf("offset=%d want %d (marker must be excluded)", m.ChapterOffset, want)
	}
	if strings.Contains(m.Summary, "[注]") {
		t.Fatalf("summary contains marker: %q", m.Summary)
	}
}

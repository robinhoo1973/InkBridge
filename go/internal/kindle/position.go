package kindle

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"

	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
)

// MappedProgress is a Kindle reader position translated into the chapter
// coordinates used by the WeRead progress payload.
type MappedProgress struct {
	KindlePosition int64
	ChapterIndex   int
	ChapterTitle   string
	ChapterOffset  int // rune offset in the chapter's original text
	Progress       int // 0-100, character weighted
	Summary        string
}

// MapKindlePosition locates a byte offset from the Kindle text stream in the
// EPUB chapter index. It anchors on a text window around the position rather
// than assuming identical markup between AZW3 chunks and EPUB XHTML.
func MapKindlePosition(text []byte, position int64, chapters []epub.Chapter) (MappedProgress, error) {
	if position < 0 || position >= int64(len(text)) {
		return MappedProgress{}, fmt.Errorf("Kindle 阅读位置超出正文范围")
	}
	chunkStart, chunkEnd, ok := findHTMLChunk(text, int(position))
	if !ok {
		return MappedProgress{}, fmt.Errorf("Kindle 阅读位置不在正文章节内")
	}
	local := int(position) - chunkStart
	chunk := text[chunkStart:chunkEnd]
	beforeEnd, afterStart := chunkTextBounds(chunk, local)
	before := util.NormText(stripInlineNotes(epub.PlainText(chunk[:beforeEnd])))
	after := util.NormText(stripInlineNotes(epub.PlainText(chunk[afterStart:])))
	if len([]rune(before))+len([]rune(after)) < 12 {
		return MappedProgress{}, fmt.Errorf("Kindle 阅读位置附近没有可用正文")
	}
	beforeTail := tailRunes(before, 48)
	afterHead := headRunes(after, 96)

	for _, candidate := range []struct {
		needle    string
		baseRunes int
	}{
		{beforeTail + afterHead, len([]rune(beforeTail))},
		{afterHead, 0},
		{beforeTail, len([]rune(beforeTail))},
	} {
		if len([]rune(candidate.needle)) < 8 {
			continue
		}
		idx, offset, ok := matchChapter(candidate.needle, candidate.baseRunes, chapters)
		if !ok {
			continue
		}
		summary := strings.TrimSpace(stripInlineNotes(epub.PlainText(chunk[afterStart:])))
		if summary == "" {
			summary = strings.TrimSpace(string(tailRunes(stripInlineNotes(epub.PlainText(chunk[:beforeEnd])), 20)))
		}
		summary = headRunes(strings.Join(strings.Fields(summary), " "), 20)
		chapterText := stripInlineNotes(chapters[idx].Text)
		originalOffset := originalRuneOffset(chapterText, offset)
		total := 0
		seen := 0
		for i, ch := range chapters {
			n := len([]rune(util.NormText(stripInlineNotes(ch.Text))))
			total += n
			if i < idx {
				seen += n
			}
		}
		progress := 0
		if total > 0 {
			progress = (seen + offset) * 100 / total
		}
		if progress > 100 {
			progress = 100
		}
		return MappedProgress{
			KindlePosition: position,
			ChapterIndex:   idx,
			ChapterTitle:   chapters[idx].Title,
			ChapterOffset:  originalOffset,
			Progress:       progress,
			Summary:        summary,
		}, nil
	}
	return MappedProgress{}, fmt.Errorf("无法把 Kindle 位置匹配到章节正文")
}

// chunkTextBounds avoids tokenizing half a tag. Kindle positions can land on
// markup bytes, which would otherwise leak attribute text into the match
// window and summary.
func chunkTextBounds(chunk []byte, local int) (beforeEnd, afterStart int) {
	if local < 0 {
		local = 0
	}
	if local > len(chunk) {
		local = len(chunk)
	}
	lastLT := bytes.LastIndexByte(chunk[:local], '<')
	lastGT := bytes.LastIndexByte(chunk[:local], '>')
	beforeEnd = local
	if lastLT > lastGT {
		beforeEnd = lastLT
	}
	afterStart = local
	if lastLT > lastGT {
		if next := bytes.IndexByte(chunk[local:], '>'); next >= 0 {
			afterStart = local + next + 1
		}
	}
	// Byte positions may split a UTF-8 rune. Move outward to a rune
	// boundary so the tokenizer does not see a replacement character.
	for beforeEnd > 0 && beforeEnd < len(chunk) && chunk[beforeEnd]&0xC0 == 0x80 {
		beforeEnd--
	}
	for afterStart < len(chunk) && chunk[afterStart]&0xC0 == 0x80 {
		afterStart++
	}
	return beforeEnd, afterStart
}

// stripInlineNotes removes the annotated EPUB's [注] link text so Kindle
// positions map to WeRead's unmarked chapter text instead of drifting three
// characters per earlier highlight.
func stripInlineNotes(s string) string {
	return strings.ReplaceAll(s, "[注]", "")
}

func findHTMLChunk(text []byte, position int) (int, int, bool) {
	search := 0
	for search < len(text) {
		i := bytes.Index(text[search:], []byte("<html"))
		if i < 0 {
			return 0, 0, false
		}
		start := search + i
		endRel := bytes.Index(text[start:], []byte("</html>"))
		if endRel < 0 {
			return start, len(text), position >= start
		}
		end := start + endRel + len("</html>")
		if position >= start && position < end {
			return start, end, true
		}
		search = end
	}
	return 0, 0, false
}

func matchChapter(needle string, baseRunes int, chapters []epub.Chapter) (int, int, bool) {
	found := -1
	offset := 0
	matches := 0
	for i, ch := range chapters {
		norm := util.NormText(stripInlineNotes(ch.Text))
		searchFrom := 0
		for {
			at := strings.Index(norm[searchFrom:], needle)
			if at < 0 {
				break
			}
			abs := searchFrom + at
			matches++
			if found < 0 {
				found = i
				offset = len([]rune(norm[:abs])) + baseRunes
			}
			searchFrom = abs + 1
			if matches > 1 {
				return 0, 0, false
			}
		}
	}
	return found, offset, found >= 0 && matches == 1
}

func originalRuneOffset(text string, normOffset int) int {
	if normOffset <= 0 {
		return 0
	}
	count := 0
	for i, r := range []rune(text) {
		if count >= normOffset {
			return i
		}
		if r == rune(0xFEFF) || r == rune(0x200B) {
			continue
		}
		if isSpaceRune(r) {
			continue
		}
		count++
	}
	return len([]rune(text))
}

func isSpaceRune(r rune) bool {
	return unicode.IsSpace(r)
}

func headRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n])
}

func tailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[len(r)-n:])
}

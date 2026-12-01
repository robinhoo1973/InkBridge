package notes

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// Record mirrors one annotation record in the Python notes pipeline.
type Record struct {
	Kind         string `json:"kind"`
	Text         string `json:"text"`
	Note         string `json:"note"`
	Location     *int   `json:"location"`
	LocationEnd  *int   `json:"location_end"`
	Added        string `json:"added"`
	ChapterTitle string `json:"chapter_title"`
	ChapterHref  string `json:"chapter_href"`
	Matched      bool   `json:"matched"`
	Key          string `json:"key"`
}

// Extract mirrors extract_notes_for.
func Extract(b *model.Book) []Record {
	var idx *epub.Index
	if b.EPUBPath != "" {
		idx, _ = epub.Load(b.EPUBPath)
	}
	if idx == nil && b.CacheDir != "" {
		idx, _ = epub.LoadIndex(filepath.Join(b.CacheDir, "epub-index.json"))
	}
	records := make([]Record, 0, len(b.NewNotes))
	for _, c := range b.NewNotes {
		var chapter *epub.Chapter
		var unique bool
		if idx != nil {
			chapter, unique = idx.FindText(c.Text)
		}
		r := Record{
			Kind: c.Kind, Text: c.Text, Note: c.Note,
			Location: c.Location, LocationEnd: c.LocationEnd, Added: c.Added,
			Matched: chapter != nil && unique,
			Key:     b.BookID + ":" + c.StableKey(),
		}
		if chapter != nil {
			r.ChapterTitle = chapter.Title
			r.ChapterHref = chapter.Href
		}
		records = append(records, r)
	}
	return records
}

// FilterNotInCloud splits Kindle records into those missing from the current
// account's WeRead annotations and those already present. A highlight is
// compared by text; a note additionally compares its thought text.
func FilterNotInCloud(records []Record, cloud []model.Annotation) (missing, present []Record) {
	texts := map[string]bool{}
	thoughts := map[string]bool{}
	for _, a := range cloud {
		if a.IsPublic() {
			continue
		}
		text := normalizeNoteText(a.Text)
		if text == "" {
			continue
		}
		texts[text] = true
		if a.Note != "" {
			thoughts[text+"\x00"+normalizeNoteText(a.Note)] = true
		}
	}
	for _, r := range records {
		text := normalizeNoteText(r.Text)
		if text == "" {
			missing = append(missing, r)
			continue
		}
		if r.Note == "" {
			if texts[text] {
				present = append(present, r)
				continue
			}
		} else if thoughts[text+"\x00"+normalizeNoteText(r.Note)] {
			present = append(present, r)
			continue
		}
		missing = append(missing, r)
	}
	return missing, present
}

// RecordsFromAnnotations converts local cached annotations into upload
// records, so local-only notes can be pushed even without Kindle clippings.
func RecordsFromAnnotations(anns []model.Annotation) []Record {
	out := make([]Record, 0, len(anns))
	for _, a := range anns {
		if !a.Uploadable() || a.Text == "" {
			continue
		}
		kind := a.Kind
		if kind == "" {
			kind = "highlight"
		}
		out = append(out, Record{
			Kind: kind, Text: a.Text, Note: a.Note,
			ChapterTitle: a.ChapterTitle, Matched: a.ChapterTitle != "",
			Key: a.Key,
		})
	}
	return out
}

// Dedup removes duplicate upload records, preferring the first occurrence.
func Dedup(records []Record) []Record {
	seen := map[string]bool{}
	out := make([]Record, 0, len(records))
	for _, r := range records {
		key := r.Key
		if key == "" {
			key = normalizeNoteText(r.Text) + "\x00" + normalizeNoteText(r.Note)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func normalizeNoteText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// WriteFiles mirrors write_notes_files.
func WriteFiles(notesDir string, b *model.Book, records []Record) (string, error) {
	outDir := filepath.Join(notesDir, b.BookID)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	payload := map[string]any{
		"book_id": b.BookID, "title": b.Title, "author": b.Author,
		"annotations": records,
	}
	if err := writeJSON(filepath.Join(outDir, "kindle-notes.json"), payload); err != nil {
		return "", err
	}
	md := "# " + b.Title + "\n\n作者：" + b.Author + "\n来源：Kindle 原生阅读器 My Clippings\n\n"
	for i, r := range records {
		chapter := r.ChapterTitle
		if chapter == "" {
			chapter = "未知章节"
		}
		suffix := ""
		if !r.Matched {
			suffix = "（未定位）"
		}
		md += fmt.Sprintf("## %d. %s%s\n\n", i+1, chapter, suffix)
		if r.Location != nil {
			loc := fmt.Sprint(*r.Location)
			if r.LocationEnd != nil && *r.LocationEnd != *r.Location {
				loc += "-" + fmt.Sprint(*r.LocationEnd)
			}
			md += "- 位置：" + loc + "\n"
		}
		if r.Added != "" {
			md += "- 时间：" + r.Added + "\n"
		}
		md += "\n> " + r.Text + "\n\n"
		if r.Note != "" {
			md += "笔记：\n\n" + r.Note + "\n\n"
		}
	}
	if err := os.WriteFile(filepath.Join(outDir, "kindle-notes.md"), []byte(md), 0o644); err != nil {
		return "", err
	}
	// Cache copy; the plugin ignores this file.
	if b.CacheDir != "" {
		_ = writeJSON(filepath.Join(b.CacheDir, "kindle-annotations.json"), map[string]any{"annotations": records})
	}
	return outDir, nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

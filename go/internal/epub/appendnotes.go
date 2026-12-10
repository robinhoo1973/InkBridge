package epub

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// AddNotesAppendix copies the base book EPUB and appends read-only notes
// chapters to the same package. The base EPUB stays untouched so a later note
// sync can rebuild without downloading the book chapters again.
func AddNotesAppendix(basePath, outPath, bookID, title, author string, mine, public []model.Annotation) error {
	public = filterPublic(public)
	data, err := os.ReadFile(basePath)
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	entries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		entries[f.Name] = b
	}
	opfName := "OEBPS/content.opf"
	navName := "OEBPS/nav.xhtml"
	opf, ok := entries[opfName]
	if !ok {
		return fmt.Errorf("EPUB 缺少 content.opf")
	}

	var manifest, spine, navpoints []string
	addPage := func(name, heading, body string) {
		file := "Text/" + name
		entries["OEBPS/"+file] = []byte(body)
		id := "inkbridge-" + strings.TrimSuffix(name, path.Ext(name))
		manifest = append(manifest, fmt.Sprintf(`<item id="%s" href="%s" media-type="application/xhtml+xml"/>`, id, file))
		spine = append(spine, fmt.Sprintf(`<itemref idref="%s"/>`, id))
		navpoints = append(navpoints, fmt.Sprintf(`<li><a href="%s">%s</a></li>`, file, xmlEscape(heading)))
	}

	mineRefs := map[string]string{}
	noteIndex := 0
	if len(mine) > 0 {
		for i, group := range groupByChapter(mine) {
			name := fmt.Sprintf("inkbridge-notes-%04d.xhtml", i+1)
			body, pageRefs := notesPageWithRefs(group.title, title, author, group.items, &noteIndex, name)
			for key, ref := range pageRefs {
				mineRefs[key] = ref
			}
			addPage(name, group.title, body)
		}
	}
	publicRefs := map[string]string{}
	if len(public) > 0 {
		name := "inkbridge-notes-public.xhtml"
		body, pageRefs := publicNotesPageWithRefs(title, author, public, name)
		publicRefs = pageRefs
		addPage(name, "书友公开内容", body)
	}
	if len(manifest) == 0 {
		return copyFileAtomic(basePath, outPath)
	}
	cssName := "Styles/inkbridge-notes.css"
	entries["OEBPS/"+cssName] = []byte(noteCSS)
	manifest = append(manifest, `<item id="inkbridge-notes-css" href="`+cssName+`" media-type="text/css"/>`)

	opfText := string(opf)
	if i := strings.Index(opfText, "</manifest>"); i >= 0 {
		opfText = opfText[:i] + strings.Join(manifest, "") + opfText[i:]
	}
	if i := strings.Index(opfText, "</spine>"); i >= 0 {
		opfText = opfText[:i] + strings.Join(spine, "") + opfText[i:]
	}
	entries[opfName] = []byte(opfText)
	// Index the source chapters once so each marker can be aimed at the
	// chapter the annotation belongs to. Iterating the map directly would
	// choose a random chapter whenever a phrase repeats, and searching the
	// whole file can insert markup into <title> or an attribute.
	chapterTitles := map[string]string{}
	bodyOffsets := map[string]int{}
	titleRE := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	// Match <body...> case-insensitively without lowercasing the whole file:
	// unicode case folding can change byte length and shift the offset.
	bodyRE := regexp.MustCompile(`(?i)<body`)
	var textNames []string
	for name, data := range entries {
		if !strings.HasPrefix(name, "OEBPS/Text/") || strings.Contains(name, "inkbridge-notes") {
			continue
		}
		textNames = append(textNames, name)
		if m := titleRE.FindSubmatch(data); m != nil {
			chapterTitles[name] = html.UnescapeString(strings.TrimSpace(string(m[1])))
		}
		bodyOffsets[name] = -1
		if loc := bodyRE.FindIndex(data); loc != nil {
			bodyOffsets[name] = loc[0]
		}
	}
	sort.Strings(textNames)
	// Insert inline [注] links after matching highlighted text. If the text
	// is split across markup or not present, the appendix still provides a
	// readable fallback.
	insertInlineNoteMarkers(entries, textNames, chapterTitles, bodyOffsets, mine, mineRefs)
	// Only public popular highlights point back into the book body. Public
	// thoughts and reviews have no body text and stay appendix-only.
	insertInlineNoteMarkers(entries, textNames, chapterTitles, bodyOffsets, public, publicRefs)
	if nav, ok := entries[navName]; ok {
		navText := string(nav)
		if i := strings.Index(navText, "</ol>"); i >= 0 {
			navText = navText[:i] + strings.Join(navpoints, "") + navText[i:]
			entries[navName] = []byte(navText)
		}
	}
	return writeZipEntries(outPath, entries)
}

// insertInlineNoteMarkers appends a [注] link after the first occurrence of
// each annotation text that has a page#anchor reference. Annotations without a
// reference or without body text remain appendix-only.
func insertInlineNoteMarkers(entries map[string][]byte, textNames []string, chapterTitles map[string]string, bodyOffsets map[string]int, anns []model.Annotation, refs map[string]string) {
	for _, a := range anns {
		ref := refs[a.Key]
		needle := strings.TrimSpace(a.Text)
		if ref == "" || needle == "" {
			continue
		}
		marker := fmt.Sprintf(`<sup class="qqreader-footnote-ref"><a href="%s">[注]</a></sup>`, ref)
		want := strings.TrimSpace(a.ChapterTitle)
		ordered := make([]string, 0, len(textNames))
		for _, name := range textNames {
			if want != "" && chapterTitles[name] == want {
				ordered = append(ordered, name)
			}
		}
		for _, name := range textNames {
			if want != "" && chapterTitles[name] == want {
				continue
			}
			ordered = append(ordered, name)
		}
		esc := xmlEscape(needle)
		for _, name := range ordered {
			body := bodyOffsets[name]
			if body < 0 {
				continue
			}
			text := string(entries[name])
			search := text[body:]
			idx := strings.Index(search, esc)
			end := -1
			if idx >= 0 {
				end = body + idx + len(esc)
			} else if raw := strings.Index(search, needle); raw >= 0 {
				end = body + raw + len(needle)
			}
			if end < 0 || end > len(text) {
				continue
			}
			// Only splice after character data. The raw search runs over
			// markup too, so a short highlight can otherwise match inside a
			// tag or attribute (e.g. style/alt text) and corrupt the chapter.
			if lt, gt := strings.LastIndexByte(text[:end], '<'), strings.LastIndexByte(text[:end], '>'); lt > gt {
				continue
			}
			entries[name] = []byte(text[:end] + marker + text[end:])
			break
		}
	}
}

func notesPageWithRefs(heading, title, author string, anns []model.Annotation, index *int, page string) (string, map[string]string) {
	refs := map[string]string{}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>`)
	b.WriteString(xmlEscape(heading))
	b.WriteString(`</title><link rel="stylesheet" type="text/css" href="../Styles/inkbridge-notes.css"/></head><body>`)
	b.WriteString(`<h1>` + xmlEscape(heading) + `</h1>`)
	b.WriteString(`<p class="intro">《` + xmlEscape(title) + `》 · ` + xmlEscape(author) + `</p>`)
	for _, a := range anns {
		*index++
		id := fmt.Sprintf("inknote-%04d", *index)
		refs[a.Key] = page + "#" + id
		b.WriteString(`<section class="note" id="` + id + `">`)
		if a.Text != "" {
			b.WriteString(`<blockquote>` + xmlEscape(a.Text) + `</blockquote>`)
		}
		if a.Note != "" {
			b.WriteString(`<p class="thought"><span>批注</span>` + xmlEscape(a.Note) + `</p>`)
		}
		if a.Text == "" && a.Note == "" {
			b.WriteString(`<p class="thought">（空笔记）</p>`)
		}
		b.WriteString(`</section>`)
	}
	b.WriteString(`</body></html>`)
	return b.String(), refs
}

// publicNotesPageWithRefs renders the public appendix with stable anchors on
// popular highlights and returns their page#anchor links. Thoughts and reviews
// are not tied to the book body, so they get no anchor and stay appendix-only.
func publicNotesPageWithRefs(title, author string, anns []model.Annotation, page string) (string, map[string]string) {
	refs := map[string]string{}
	anchor := 0
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	body.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>书友公开内容</title><link rel="stylesheet" type="text/css" href="../Styles/inkbridge-notes.css"/></head><body>`)
	body.WriteString(`<h1>书友公开内容</h1>`)
	body.WriteString(`<p class="intro">《` + xmlEscape(title) + `》 · ` + xmlEscape(author) + `</p>`)
	body.WriteString(`<p class="notice">以下内容来自微信读书公开书评、热门划线和公开想法，只读展示，不属于我的笔记，不会上传。</p>`)
	for _, group := range []struct{ kind, label string }{
		{"bestbookmark", "热门划线"},
		{"thought", "书友想法"},
		{"review", "书友书评"},
	} {
		var rows []model.Annotation
		for _, a := range anns {
			if publicSourceKind(a) == group.kind {
				rows = append(rows, a)
			}
		}
		if len(rows) == 0 {
			continue
		}
		body.WriteString(`<h2>` + group.label + `</h2>`)
		for _, a := range rows {
			sectionID := ""
			if publicInlineAnchor(a) {
				anchor++
				sectionID = fmt.Sprintf("inkpub-%04d", anchor)
				refs[a.Key] = page + "#" + sectionID
			}
			body.WriteString(`<section class="note public"`)
			if sectionID != "" {
				body.WriteString(` id="` + sectionID + `"`)
			}
			body.WriteString(`>`)
			badge := group.label
			if a.Author != "" {
				badge += " · " + a.Author
			}
			if group.kind == "bestbookmark" && a.Users > 0 {
				badge += fmt.Sprintf(" · %d 人划线", a.Users)
			}
			body.WriteString(`<div class="badge">` + xmlEscape(badge) + `</div>`)
			if a.Text != "" {
				body.WriteString(`<blockquote>` + xmlEscape(a.Text) + `</blockquote>`)
			}
			if a.Note != "" {
				body.WriteString(`<p class="thought">` + xmlEscape(a.Note) + `</p>`)
			}
			var meta []string
			if a.ChapterTitle != "" {
				meta = append(meta, a.ChapterTitle)
			}
			if a.Range != "" {
				meta = append(meta, a.Range)
			}
			if a.Likes > 0 {
				meta = append(meta, fmt.Sprintf("%d 赞", a.Likes))
			}
			if a.Star > 0 {
				meta = append(meta, fmt.Sprintf("%d 星", a.Star/20))
			}
			if len(meta) > 0 {
				body.WriteString(`<p class="meta">` + xmlEscape(strings.Join(meta, " · ")) + `</p>`)
			}
			body.WriteString(`</section>`)
		}
	}
	body.WriteString(`</body></html>`)
	return body.String(), refs
}

// publicInlineAnchor reports whether a public row can be linked from chapter
// text. Only popular highlights quote body text; thoughts and reviews do not.
func publicInlineAnchor(a model.Annotation) bool {
	switch publicSourceKind(a) {
	case "bestbookmark", "highlight":
		return strings.TrimSpace(a.Text) != ""
	default:
		return false
	}
}

func writeZipEntries(outPath string, entries map[string][]byte) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(outPath), "."+filepath.Base(outPath)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	zw := zip.NewWriter(f)
	write := func(name string, data []byte, store bool) error {
		method := uint16(zip.Deflate)
		if store {
			method = zip.Store
		}
		h := &zip.FileHeader{Name: name, Method: method}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := write("mimetype", []byte("application/epub+zip"), true); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	// Map iteration order is randomized; sort names so the same notes produce
	// the same EPUB bytes and the delivery content hash stays reproducible.
	names := make([]string, 0, len(entries))
	for name := range entries {
		if name != "mimetype" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := write(name, entries[name], false); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func copyFileAtomic(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

package epub

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// BuildNotesBook writes a standalone EPUB containing the pulled WeRead notes
// for one book. It is intentionally separate from the book EPUB: replacing the
// original AZW3 would drop the Kindle .sdr reading position and native notes.
func BuildNotesBook(bookID, title, author, outPath string, anns []model.Annotation) error {
	if len(anns) == 0 {
		return fmt.Errorf("没有可生成的笔记")
	}
	if title == "" {
		title = "读书笔记"
	}
	groups := groupByChapter(anns)

	tmpDir, err := os.MkdirTemp("", "inkbridge-notes-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	for _, dir := range []string{"OEBPS/Text", "OEBPS/Styles", "META-INF"} {
		if err := os.MkdirAll(filepath.Join(tmpDir, dir), 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "Styles", "notes.css"), []byte(noteCSS), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "mimetype"), []byte("application/epub+zip"), 0o644); err != nil {
		return err
	}
	container := `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	if err := os.WriteFile(filepath.Join(tmpDir, "META-INF", "container.xml"), []byte(container), 0o644); err != nil {
		return err
	}

	var manifest, spine, navpoints []string
	for i, group := range groups {
		name := fmt.Sprintf("notes-%04d.xhtml", i+1)
		var body strings.Builder
		body.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
		body.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>`)
		body.WriteString(xmlEscape(group.title))
		body.WriteString(`</title><link rel="stylesheet" type="text/css" href="../Styles/notes.css"/></head><body>`)
		body.WriteString(`<h1>` + xmlEscape(group.title) + `</h1>`)
		if i == 0 {
			body.WriteString(`<p class="intro">《` + xmlEscape(title) + `》 · ` + xmlEscape(author) + `</p>`)
		}
		for _, a := range group.items {
			body.WriteString(`<section class="note">`)
			if a.Text != "" {
				body.WriteString(`<blockquote>` + xmlEscape(a.Text) + `</blockquote>`)
			}
			if a.Note != "" {
				body.WriteString(`<p class="thought"><span>批注</span>` + xmlEscape(a.Note) + `</p>`)
			}
			if a.Text == "" && a.Note == "" {
				body.WriteString(`<p class="thought">（空笔记）</p>`)
			}
			body.WriteString(`</section>`)
		}
		body.WriteString(`</body></html>`)
		if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "Text", name), []byte(body.String()), 0o644); err != nil {
			return err
		}
		manifest = append(manifest, fmt.Sprintf(`<item id="n%d" href="Text/%s" media-type="application/xhtml+xml"/>`, i+1, name))
		spine = append(spine, fmt.Sprintf(`<itemref idref="n%d"/>`, i+1))
		navpoints = append(navpoints, fmt.Sprintf(`<li><a href="Text/%s">%s</a></li>`, name, xmlEscape(group.title)))
	}
	manifest = append(manifest, `<item id="css" href="Styles/notes.css" media-type="text/css"/>`)
	nav := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>目录</title></head><body><nav epub:type="toc"><h1>目录</h1><ol>` +
		strings.Join(navpoints, "") + `</ol></nav></body></html>`
	if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "nav.xhtml"), []byte(nav), 0o644); err != nil {
		return err
	}
	manifest = append(manifest, `<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`)

	sum := md5.Sum([]byte(bookID + ":notes:" + time.Now().UTC().Format(time.RFC3339)))
	uid := "urn:inkbridge:notes:" + hex.EncodeToString(sum[:])
	opf := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:identifier id="id">` + uid + `</dc:identifier>` +
		`<dc:title>` + xmlEscape(title+" - 读书笔记") + `</dc:title>` +
		`<dc:creator>` + xmlEscape(author) + `</dc:creator>` +
		`<dc:language>zh-CN</dc:language><meta property="dcterms:modified">` +
		time.Now().UTC().Format("2006-01-02T15:04:05Z") + `</meta></metadata><manifest>` +
		strings.Join(manifest, "") + `</manifest><spine>` + strings.Join(spine, "") + `</spine></package>`
	if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "content.opf"), []byte(opf), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpOut := strings.TrimSuffix(outPath, filepath.Ext(outPath)) + ".tmp.epub"
	if err := writeEPUB(tmpDir, tmpOut); err != nil {
		return err
	}
	return os.Rename(tmpOut, outPath)
}

type noteGroup struct {
	title string
	items []model.Annotation
}

func groupByChapter(anns []model.Annotation) []noteGroup {
	index := map[string]int{}
	var out []noteGroup
	for _, a := range anns {
		title := strings.TrimSpace(a.ChapterTitle)
		if title == "" {
			title = "未分章"
		}
		i, ok := index[title]
		if !ok {
			i = len(out)
			index[title] = i
			out = append(out, noteGroup{title: title})
		}
		out[i].items = append(out[i].items, a)
	}
	return out
}

const noteCSS = `body{font-family:serif;line-height:1.7;margin:1.2em}
h1{font-size:1.25em;border-bottom:1px solid #bbb;padding-bottom:.3em}
.intro{color:#666;font-size:.9em}
.note{margin:1em 0;padding:.2em 0 .8em;border-bottom:1px solid #ddd}
blockquote{margin:.2em 0;padding:.2em 0 .2em .8em;border-left:3px solid #2a6672;color:#222}
.thought{margin:.5em 0 0;color:#444}
.thought span{font-size:.75em;color:#2a6672;margin-right:.5em}`

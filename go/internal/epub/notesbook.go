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
	return BuildNotesBookWithPublic(bookID, title, author, outPath, anns, nil)
}

// BuildNotesBookWithPublic adds a separate read-only appendix for public
// WeRead content. Public rows never share the "my notes" sections.
func BuildNotesBookWithPublic(bookID, title, author, outPath string, anns, public []model.Annotation) error {
	public = filterPublic(public)
	if len(anns) == 0 && len(public) == 0 {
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
	if len(public) > 0 {
		const publicName = "notes-public.xhtml"
		body := publicChapter(title, author, public)
		if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "Text", publicName), []byte(body), 0o644); err != nil {
			return err
		}
		manifest = append(manifest, `<item id="npub" href="Text/`+publicName+`" media-type="application/xhtml+xml"/>`)
		spine = append(spine, `<itemref idref="npub"/>`)
		navpoints = append(navpoints, `<li><a href="Text/`+publicName+`">书友公开内容</a></li>`)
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

func filterPublic(anns []model.Annotation) []model.Annotation {
	out := make([]model.Annotation, 0, len(anns))
	for _, a := range anns {
		if a.IsPublic() && (a.Text != "" || a.Note != "") {
			out = append(out, a)
		}
	}
	return out
}

func publicSourceKind(a model.Annotation) string {
	if a.SourceKind != "" {
		return a.SourceKind
	}
	switch a.Kind {
	case "highlight":
		return "bestbookmark"
	case "review":
		return "review"
	default:
		return "thought"
	}
}

func publicChapter(title, author string, anns []model.Annotation) string {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	body.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>书友公开内容</title><link rel="stylesheet" type="text/css" href="../Styles/notes.css"/></head><body>`)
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
			body.WriteString(`<section class="note public">`)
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
	return body.String()
}

const noteCSS = `body{font-family:serif;line-height:1.7;margin:1.2em}
h1{font-size:1.25em;border-bottom:1px solid #bbb;padding-bottom:.3em}
h2{font-size:1.1em;margin-top:1.4em;color:#2a6672}
.intro{color:#666;font-size:.9em}
.notice{color:#7a4d00;background:#fff7e6;padding:.6em .8em;font-size:.85em}
.note{margin:1em 0;padding:.2em 0 .8em;border-bottom:1px solid #ddd}
blockquote{margin:.2em 0;padding:.2em 0 .2em .8em;border-left:3px solid #2a6672;color:#222}
.thought{margin:.5em 0 0;color:#444}
.thought span{font-size:.75em;color:#2a6672;margin-right:.5em}
.public{border-left:3px solid #b45309;padding-left:.8em}
.badge{font-size:.78em;color:#b45309;margin-bottom:.3em}
.meta{color:#777;font-size:.8em;margin:.3em 0 0}`

package epub

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	xhtml "golang.org/x/net/html"

	"github.com/robinhoo1973/InkBridge/go/internal/util"
)

// Chapter is the Go equivalent of the Python Chapter dataclass.
type Chapter struct {
	Title string
	Href  string
	Text  string
}

// Index is a parsed EPUB chapter index.
type Index struct {
	Path      string
	Chapters  []Chapter
	normTexts []string
}

type manifestItem struct {
	href  string
	mtype string
}

var (
	containerRE = regexp.MustCompile(`full-path\s*=\s*"([^"]+)"`)
	manifestRE  = regexp.MustCompile(`(?is)<manifest[^>]*>(.*?)</manifest>`)
	itemRE      = regexp.MustCompile(`(?i)<item\b([^>]*)/?>`)
	attrRE      = regexp.MustCompile(`([A-Za-z0-9_:-]+)\s*=\s*"([^"]*)"`)
	spineRE     = regexp.MustCompile(`(?is)<spine[^>]*>(.*?)</spine>`)
	itemrefRE   = regexp.MustCompile(`(?i)<itemref\b[^>]*idref\s*=\s*"([^"]+)"`)
	navMapRE    = regexp.MustCompile(`(?is)<navMap\b[^>]*>(.*?)</navMap>`)
	ncxTokenRE  = regexp.MustCompile(`(?is)<text\b[^>]*>(.*?)</text>|<content\b[^>]*src\s*=\s*"([^"]+)"`)
	anchorRE    = regexp.MustCompile(`(?is)<a\b[^>]*href\s*=\s*"([^"]+)"[^>]*>(.*?)</a>`)
	tagRE       = regexp.MustCompile(`(?s)<[^>]+>`)
)

// SaveIndex stores the chapter index so notes can still be matched after the
// intermediate EPUB is deleted.
func SaveIndex(path string, idx *Index) error {
	if idx == nil {
		return fmt.Errorf("EPUB 索引为空")
	}
	data, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// LoadIndex reads a chapter index saved by SaveIndex.
func LoadIndex(path string) (*Index, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, err
	}
	return &idx, nil
}

// Load parses an EPUB into chapters, mirroring the Python EpubIndex.
func Load(file string) (*Index, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	names := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		names[f.Name] = f
	}
	idx := &Index{Path: file}
	opfPath, err := findOPF(names)
	if err != nil {
		return nil, err
	}
	opfDir := path.Dir(opfPath)
	if opfDir == "." {
		opfDir = ""
	}
	opf, err := readZip(names, opfPath)
	if err != nil {
		return nil, err
	}
	manifest := map[string]manifestItem{}
	if m := manifestRE.FindSubmatch(opf); m != nil {
		for _, item := range itemRE.FindAllSubmatch(m[1], -1) {
			attrs := map[string]string{}
			for _, pair := range attrRE.FindAllSubmatch(item[1], -1) {
				attrs[string(pair[1])] = string(pair[2])
			}
			iid, href := attrs["id"], attrs["href"]
			if iid == "" || href == "" {
				continue
			}
			mtype := attrs["media-type"]
			for _, p := range strings.Fields(attrs["properties"]) {
				if p == "nav" {
					mtype += "+nav"
				}
			}
			manifest[iid] = manifestItem{href: href, mtype: mtype}
		}
	}
	var spine []string
	if m := spineRE.FindSubmatch(opf); m != nil {
		for _, ref := range itemrefRE.FindAllSubmatch(m[1], -1) {
			spine = append(spine, string(ref[1]))
		}
	}
	toc := parseTOC(z, names, opfDir, manifest)
	htmlSuffixRE := regexp.MustCompile(`(?i)\.x?html?$`)
	for _, iid := range spine {
		item, ok := manifest[iid]
		if !ok {
			continue
		}
		// Inline-note appendix pages are not book chapters. Indexing their
		// quotes would make FindText ambiguous and mark Kindle clippings as
		// unmatched, so they must never enter the clipping-matching index.
		if strings.Contains(item.href, "inkbridge-notes") {
			continue
		}
		if !strings.Contains(item.mtype, "html") && !htmlSuffixRE.MatchString(item.href) {
			continue
		}
		full := join(opfDir, item.href)
		data, err := readZip(names, full)
		if err != nil {
			continue
		}
		text := stripHTML(data)
		title := chapterTitle(toc, item.href, full)
		if title == "" {
			base := path.Base(item.href)
			title = strings.TrimSuffix(base, path.Ext(base))
		}
		idx.Chapters = append(idx.Chapters, Chapter{Title: title, Href: full, Text: text})
	}
	return idx, nil
}

func findOPF(names map[string]*zip.File) (string, error) {
	if data, err := readZip(names, "META-INF/container.xml"); err == nil {
		if m := containerRE.FindSubmatch(data); m != nil {
			if _, ok := names[string(m[1])]; ok {
				return string(m[1]), nil
			}
		}
	}
	keys := make([]string, 0, len(names))
	for name := range names {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		if strings.HasSuffix(strings.ToLower(name), ".opf") {
			return name, nil
		}
	}
	return "", fmt.Errorf("EPUB 无 OPF")
}

func readZip(names map[string]*zip.File, name string) ([]byte, error) {
	f, ok := names[name]
	if !ok {
		return nil, fmt.Errorf("EPUB 缺少文件: %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var b bytes.Buffer
	_, err = b.ReadFrom(r)
	return b.Bytes(), err
}

func join(base, href string) string {
	if i := strings.IndexByte(href, '#'); i >= 0 {
		href = href[:i]
	}
	if decoded, err := url.PathUnescape(href); err == nil {
		href = decoded
	}
	if base == "" {
		return path.Clean(href)
	}
	return path.Join(base, href)
}

func parseTOC(z *zip.ReadCloser, names map[string]*zip.File, opfDir string, manifest map[string]manifestItem) [][2]string {
	var toc [][2]string
	var ncx string
	for _, item := range manifest {
		if strings.Contains(item.mtype, "dtbncx") {
			ncx = item.href
			break
		}
	}
	if ncx != "" {
		full := join(opfDir, ncx)
		if data, err := readZip(names, full); err == nil {
			block := data
			if m := navMapRE.FindSubmatch(block); m != nil {
				block = m[1]
			}
			lastText := ""
			for _, m := range ncxTokenRE.FindAllSubmatch(block, -1) {
				if m[2] == nil {
					lastText = html.UnescapeString(strings.TrimSpace(tagRE.ReplaceAllString(string(m[1]), "")))
					continue
				}
				if lastText != "" {
					toc = append(toc, [2]string{join(path.Dir(full), string(m[2])), lastText})
					lastText = ""
				}
			}
		}
	}
	if len(toc) > 0 {
		return toc
	}
	var candidates []string
	seen := map[string]bool{}
	for _, item := range manifest {
		if strings.Contains(item.mtype, "nav") || strings.HasSuffix(strings.ToLower(item.href), "nav.xhtml") {
			if !seen[item.href] {
				seen[item.href] = true
				candidates = append(candidates, item.href)
			}
		}
	}
	sort.Strings(candidates)
	for _, cand := range candidates {
		full := join(opfDir, cand)
		data, err := readZip(names, full)
		if err != nil {
			continue
		}
		for _, m := range anchorRE.FindAllSubmatch(data, -1) {
			title := html.UnescapeString(strings.TrimSpace(tagRE.ReplaceAllString(string(m[2]), "")))
			toc = append(toc, [2]string{join(path.Dir(full), string(m[1])), title})
		}
		if len(toc) > 0 {
			break
		}
	}
	return toc
}

func chapterTitle(toc [][2]string, href, full string) string {
	hrefNorm := href
	if i := strings.IndexByte(hrefNorm, '#'); i >= 0 {
		hrefNorm = hrefNorm[:i]
	}
	if decoded, err := url.PathUnescape(hrefNorm); err == nil {
		hrefNorm = decoded
	}
	for _, pair := range toc {
		if pair[0] == full {
			return pair[1]
		}
	}
	for _, pair := range toc {
		if strings.HasSuffix(pair[0], "/"+hrefNorm) {
			return pair[1]
		}
	}
	base := path.Base(hrefNorm)
	var titles []string
	for _, pair := range toc {
		if path.Base(pair[0]) == base {
			titles = append(titles, pair[1])
		}
	}
	if len(titles) > 0 {
		unique := true
		for _, title := range titles[1:] {
			if title != titles[0] {
				unique = false
				break
			}
		}
		if unique {
			return titles[0]
		}
	}
	return ""
}

// stripHTML mirrors _TextCollector: skip script/style/head and concatenate
// text nodes.
// PlainText extracts readable text using the same tokenizer rules as the
// chapter index. Kindle progress mapping needs identical text normalization.
func PlainText(data []byte) string {
	return stripHTML(data)
}

func stripHTML(data []byte) string {
	z := xhtml.NewTokenizer(bytes.NewReader(data))
	skip := 0
	var b strings.Builder
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			return b.String()
		}
		switch tt {
		case xhtml.StartTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style", "head":
				skip++
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style", "head":
				if skip > 0 {
					skip--
				}
			}
		case xhtml.TextToken:
			if skip == 0 {
				b.WriteString(html.UnescapeString(string(z.Text())))
			}
		}
	}
}

// FindText mirrors EpubIndex.find_text.
func (idx *Index) FindText(needle string) (*Chapter, bool) {
	// Inline-note markers are injected into the main book text as "[注]"
	// link text. They are not part of the prose, so a Kindle clipping made
	// before (or across) a marker insertion must still match the chapter
	// text. Strip the marker text from both sides before comparing.
	n := strings.ReplaceAll(util.NormText(needle), "[注]", "")
	if len([]rune(n)) < 4 {
		return nil, false
	}
	if idx.normTexts == nil {
		idx.normTexts = make([]string, len(idx.Chapters))
		for i := range idx.Chapters {
			idx.normTexts[i] = strings.ReplaceAll(util.NormText(idx.Chapters[i].Text), "[注]", "")
		}
	}
	var hits []*Chapter
	for i := range idx.Chapters {
		if strings.Contains(idx.normTexts[i], n) {
			hits = append(hits, &idx.Chapters[i])
		}
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	if len(hits) > 1 {
		return hits[0], false
	}
	runes := []rune(n)
	head := string(runes[:min(20, len(runes))])
	tail := string(runes[max(0, len(runes)-20):])
	var candidates []*Chapter
	for i := range idx.Chapters {
		if strings.Contains(idx.normTexts[i], head) && strings.Contains(idx.normTexts[i], tail) {
			candidates = append(candidates, &idx.Chapters[i])
		}
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	if len(candidates) > 0 {
		return candidates[0], false
	}
	return nil, false
}

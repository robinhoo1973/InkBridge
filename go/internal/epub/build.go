package epub

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Source is the subset of a WeRead session needed by the EPUB builder.
type Source interface {
	Chapters(bookID string) ([]map[string]any, error)
	ReaderState(bookID string, chapterUID any) (string, error)
	ReaderURL(bookID string, chapterUID any) string
	Shard(bookID string, chapterUID any, psvts, endpoint string, style bool) (string, error)
	DecodeShards(shards ...string) (string, error)
	Asset(rawURL, referer string) ([]byte, error)
}

// GeneratorVersion changes whenever the generated EPUB content must be
// rebuilt (for example when note markers become footnotes). Cached EPUBs and
// AZW3 files carrying an older value are treated as stale.
const GeneratorVersion = 5

// Options controls progress, cancellation, and diagnostics.
type Options struct {
	Context  context.Context
	CoverURL string
	Progress func(done, total int, label string)
	Logf     func(format string, args ...any)
	// OnCover reports whether a usable cover image was embedded. It lets the
	// caller avoid marking a cover-less build as current.
	OnCover func(embedded bool)
}

type chapterBuilder struct {
	files  [][3]any // href string, data []byte, mediaType string
	images map[string]string
	used   map[string]bool
}

func (b *chapterBuilder) addImage(name string, data []byte) string {
	ext, mediaType := imageKind(data)
	if ext == "" {
		return ""
	}
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if stem == "" {
		stem = "img"
	}
	stem = unsafeNameRE.ReplaceAllString(stem, "_")
	filename := stem + ext
	base := filename
	for i := 2; b.used[filename]; i++ {
		filename = strings.TrimSuffix(base, path.Ext(base)) + "-" + strconv.Itoa(i) + ext
	}
	b.used[filename] = true
	href := "images/" + filename
	b.files = append(b.files, [3]any{href, data, mediaType})
	b.images[path.Base(name)] = href
	return href
}

var (
	unsafeNameRE = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	linkRelRE    = regexp.MustCompile(`(?i)<link\b[^>]*rel=["']?stylesheet["']?[^>]*>`)
	linkCSSRE    = regexp.MustCompile(`(?i)<link\b[^>]*href=["'][^"']*\.css["'][^>]*>`)
	badCSSLinkRE = regexp.MustCompile(`(?im)^[^\n]*stylesheets?\.css[^\n]*$`)
	assetRE      = regexp.MustCompile(`(?i)(src|href)=("([^"]+)"|'([^']+)')`)
)

func imageKind(data []byte) (string, string) {
	// Use the standard library's content sniffer first; cover the image types
	// it does not recognize with the spec-defined signatures.
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return ".jpg", "image/jpeg"
	case "image/png":
		return ".png", "image/png"
	case "image/gif":
		return ".gif", "image/gif"
	case "image/webp":
		return ".webp", "image/webp"
	}
	switch {
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", "image/webp"
	case len(data) >= 2 && string(data[:2]) == "BM":
		return ".bmp", "image/bmp"
	default:
		return "", ""
	}
}

func tarImages(data []byte) map[string][]byte {
	out := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil || len(body) == 0 {
			continue
		}
		if _, mt := imageKind(body); mt != "" {
			name := path.Base(hdr.Name)
			if strings.Contains(strings.ToLower(name), "note") {
				continue
			}
			out[name] = body
		}
	}
	return out
}

func rewriteAssets(ctx context.Context, src Source, text, rawURL, referer string, builder *chapterBuilder, logf func(string, ...any)) string {
	tarMap := map[string]string{}
	if rawURL != "" {
		if data, err := src.Asset(rawURL, referer); err != nil {
			logf("  资源包下载失败: %v", err)
		} else {
			for name, body := range tarImages(data) {
				if href := builder.addImage(name, body); href != "" {
					tarMap[name] = href
				}
			}
		}
	}
	return assetRE.ReplaceAllStringFunc(text, func(match string) string {
		if ctx.Err() != nil {
			return match
		}
		m := assetRE.FindStringSubmatch(match)
		attr, quoted := m[1], m[2]
		quote := quoted[:1]
		srcURL := m[3]
		if srcURL == "" {
			srcURL = m[4]
		}
		if strings.HasPrefix(srcURL, "data:") {
			return match
		}
		// Repair the malformed forms seen in WeRead chapter HTML before the
		// remote check; otherwise they fall through as relative paths and never
		// reach Asset.
		if strings.HasPrefix(srcURL, "https:/") && !strings.HasPrefix(srcURL, "https://") {
			srcURL = "https://" + strings.TrimPrefix(srcURL, "https:/")
		} else if strings.HasPrefix(srcURL, "http:/") && !strings.HasPrefix(srcURL, "http://") {
			srcURL = "http://" + strings.TrimPrefix(srcURL, "http:/")
		}
		if strings.HasPrefix(srcURL, "//") {
			srcURL = "https:" + srcURL
		}
		if strings.Contains(srcURL, "res.wereawvqq.com") {
			srcURL = strings.ReplaceAll(srcURL, "res.wereawvqq.com", "res.weread.qq.com")
		}
		if strings.HasPrefix(srcURL, "http://") || strings.HasPrefix(srcURL, "https://") {
			data, err := src.Asset(srcURL, referer)
			if err != nil {
				return match
			}
			parsed, err := url.Parse(srcURL)
			if err != nil || parsed == nil {
				return match
			}
			name := path.Base(parsed.Path)
			if name == "" || name == "." || name == "/" {
				name = "remote"
			}
			if href := builder.addImage(name, data); href != "" {
				return attr + "=" + quote + "../" + href + quote
			}
			return match
		}
		parsed, err := url.Parse(srcURL)
		if err != nil || parsed == nil {
			return match
		}
		base := path.Base(parsed.Path)
		href := tarMap[base]
		if href == "" {
			href = builder.images[base]
		}
		if href != "" {
			return attr + "=" + quote + "../" + href + quote
		}
		return match
	})
}

// BuildFromWeRead mirrors build_epub_from_weread.
func BuildFromWeRead(src Source, bookID, title, author, outPath string, opts Options) error {
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	chapters, err := src.Chapters(bookID)
	if err != nil {
		return err
	}
	if len(chapters) == 0 {
		return fmt.Errorf("没有可下载章节: %s", title)
	}
	total := len(chapters)
	if opts.Progress != nil {
		opts.Progress(0, total, title)
	}
	builder := &chapterBuilder{images: map[string]string{}, used: map[string]bool{}}
	type renderedChapter struct{ title, xhtml string }
	var rendered []renderedChapter
	cssText := ""
	cssAttempts := 0

	uid := chapters[0]["chapterUid"]
	psvts, err := src.ReaderState(bookID, uid)
	if err != nil {
		return err
	}
	type chapterResult struct {
		title string
		xhtml string
		err   error
	}
	results := make([]chapterResult, len(chapters))
	work := make(chan int, len(chapters))
	// Leave cores for Fyne and AZW3 conversion on small ARM devices. Four
	// chapter workers saturate a Pi and make the window feel frozen even
	// though the Go worker is technically off the UI goroutine.
	workers := runtime.GOMAXPROCS(0) / 2
	if workers > 3 {
		workers = 3
	}
	if workers < 1 {
		workers = 1
	}
	if len(chapters) < workers {
		workers = len(chapters)
	}
	var wg sync.WaitGroup
	var completed atomic.Int64
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range work {
				if ctx.Err() != nil {
					return
				}
				ch := chapters[i]
				title := stringOr(ch["title"], fmt.Sprintf("第 %d 章", i+1))
				xhtml, err := fetchChapter(ctx, src, bookID, ch["chapterUid"], title, psvts, logf)
				results[i] = chapterResult{title: title, xhtml: xhtml, err: err}
				if opts.Progress != nil {
					opts.Progress(int(completed.Add(1)), total, title)
				}
			}
		}()
	}
	for i := range chapters {
		work <- i
	}
	close(work)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, res := range results {
		if res.xhtml == "" {
			logf("  章节失败（%s）: %v", res.title, res.err)
		} else {
			xhtml := expandFootnoteImages(res.xhtml)
			xhtml = rewriteAssets(ctx, src, xhtml, stringOr(chapters[i]["tar"], ""), src.ReaderURL(bookID, chapters[i]["chapterUid"]), builder, logf)
			if cssText == "" && cssAttempts < 3 {
				cssAttempts++
				if decoded, err := src.DecodeShards(mustShard(src, bookID, chapters[i]["chapterUid"], psvts, "e_2", true)); err == nil {
					cssText = decoded
				}
			}
			rendered = append(rendered, renderedChapter{res.title, xhtml})
		}
	}
	if len(rendered) == 0 {
		return fmt.Errorf("全部章节下载失败: %s", title)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range rendered {
		x := rendered[i].xhtml
		x = linkRelRE.ReplaceAllString(x, "")
		x = linkCSSRE.ReplaceAllString(x, "")
		x = badCSSLinkRE.ReplaceAllString(x, "")
		if cssText != "" && !strings.Contains(x, "<style") && strings.Contains(x, "</head>") {
			x = strings.Replace(x, "</head>", `<link rel="stylesheet" type="text/css" href="../Styles/styles.css"/></head>`, 1)
		}
		rendered[i].xhtml = x
	}

	tmpDir, err := os.MkdirTemp("", "inkbridge-epub-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	for _, dir := range []string{"OEBPS/Text", "OEBPS/Styles", "OEBPS/images", "META-INF"} {
		if err := os.MkdirAll(filepath.Join(tmpDir, dir), 0o755); err != nil {
			return err
		}
	}
	coverManifest := ""
	coverMeta := ""
	if strings.TrimSpace(opts.CoverURL) != "" {
		if data, err := src.Asset(opts.CoverURL, "https://weread.qq.com/"); err == nil {
			if ext, mediaType := imageKind(data); ext != "" {
				name := "cover" + ext
				if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "images", name), data, 0o644); err == nil {
					// Reserve the name so a chapter image called cover.<ext>
					// cannot overwrite the package cover later.
					builder.used[name] = true
					coverManifest = fmt.Sprintf(`<item id="cover-image" href="images/%s" media-type="%s" properties="cover-image"/>`, name, mediaType)
					coverMeta = `<meta name="cover" content="cover-image"/>`
				}
			}
		}
	}
	if opts.OnCover != nil {
		opts.OnCover(coverManifest != "")
	}
	var manifest, spine, navpoints []string
	if coverManifest != "" {
		manifest = append(manifest, coverManifest)
	}
	for i, ch := range rendered {
		name := fmt.Sprintf("chapter-%04d.xhtml", i+1)
		if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "Text", name), []byte(ch.xhtml), 0o644); err != nil {
			return err
		}
		manifest = append(manifest, fmt.Sprintf(`<item id="ch%d" href="Text/%s" media-type="application/xhtml+xml"/>`, i+1, name))
		spine = append(spine, fmt.Sprintf(`<itemref idref="ch%d"/>`, i+1))
		navpoints = append(navpoints, fmt.Sprintf(`<li><a href="Text/%s">%s</a></li>`, name, xmlEscape(ch.title)))
	}
	for _, item := range builder.files {
		href, data, mediaType := item[0].(string), item[1].([]byte), item[2].(string)
		target := filepath.Join(tmpDir, "OEBPS", filepath.FromSlash(href))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		manifest = append(manifest, fmt.Sprintf(`<item id="a%d" href="%s" media-type="%s"/>`, len(manifest), href, mediaType))
	}
	if cssText != "" {
		cssText = rewriteCSSImages(cssText, builder)
		cssText += "\n.qqreader-footnote-ref a{color:#2563eb;text-decoration:none;font-size:0.75em;vertical-align:super}\n.footnotes{margin-top:1.2em;font-size:0.88em;color:#444}\n.footnotes hr{border:0;border-top:1px solid #bbb}\n.footnotes li{margin:.35em 0}\n.fn-back{text-decoration:none;margin-left:.3em}"
		if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "Styles", "styles.css"), []byte(cssText), 0o644); err != nil {
			return err
		}
		manifest = append(manifest, `<item id="css" href="Styles/styles.css" media-type="text/css"/>`)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "mimetype"), []byte("application/epub+zip"), 0o644); err != nil {
		return err
	}
	container := `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	if err := os.WriteFile(filepath.Join(tmpDir, "META-INF", "container.xml"), []byte(container), 0o644); err != nil {
		return err
	}
	nav := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>目录</title></head><body><nav epub:type="toc"><h1>目录</h1><ol>` +
		strings.Join(navpoints, "") + `</ol></nav></body></html>`
	if err := os.WriteFile(filepath.Join(tmpDir, "OEBPS", "nav.xhtml"), []byte(nav), 0o644); err != nil {
		return err
	}
	manifest = append(manifest, `<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`)
	sum := md5.Sum([]byte(fmt.Sprintf("%s:%d", bookID, time.Now().UnixNano())))
	bookUID := "urn:wrsync:" + hex.EncodeToString(sum[:])
	opf := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:identifier id="id">` + bookUID + `</dc:identifier>` +
		`<dc:title>` + xmlEscape(title) + `</dc:title>` +
		`<dc:creator>` + xmlEscape(author) + `</dc:creator>` +
		`<dc:language>zh-CN</dc:language>` + coverMeta + `<meta name="inkbridge-generator" content="` + strconv.Itoa(GeneratorVersion) + `"/><meta property="dcterms:modified">` +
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

func fetchChapter(ctx context.Context, src Source, bookID string, uid any, chTitle, psvts string, logf func(string, ...any)) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var xhtml string
		e0, err := src.Shard(bookID, uid, psvts, "e_0", false)
		if err != nil {
			lastErr = err
		} else if strings.HasPrefix(e0, "{") && strings.Contains(e0, `"bookId"`) {
			t0, err := src.Shard(bookID, uid, psvts, "t_0", false)
			if err != nil {
				lastErr = err
			} else {
				t1, err := src.Shard(bookID, uid, psvts, "t_1", false)
				if err != nil {
					t1 = ""
				}
				plain, err := src.DecodeShards(t0, t1)
				if err != nil {
					lastErr = err
				} else {
					var paras []string
					for _, line := range strings.Split(strings.ReplaceAll(plain, "\r", "\n"), "\n") {
						if line = strings.TrimSpace(line); line != "" {
							paras = append(paras, "<p>"+xmlEscape(line)+"</p>")
						}
					}
					xhtml = `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
						`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>` +
						xmlEscape(chTitle) + "</title></head><body>\n" +
						strings.Join(paras, "\n") + "\n</body></html>"
				}
			}
		} else {
			e1, err := src.Shard(bookID, uid, psvts, "e_1", false)
			if err != nil {
				lastErr = err
			} else {
				e3, err := src.Shard(bookID, uid, psvts, "e_3", false)
				if err != nil {
					lastErr = err
				} else if decoded, err := src.DecodeShards(e0, e1, e3); err != nil {
					lastErr = err
				} else {
					xhtml = decoded
				}
			}
		}
		if xhtml != "" {
			return xhtml, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(500*(attempt+1)) * time.Millisecond):
		}
		if state, err := src.ReaderState(bookID, uid); err == nil {
			psvts = state
		}
	}
	return "", lastErr
}

func mustShard(src Source, bookID string, uid any, psvts, endpoint string, style bool) string {
	out, _ := src.Shard(bookID, uid, psvts, endpoint, style)
	return out
}

func writeEPUB(tmpDir, outPath string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	write := func(name string, method uint16) (io.Writer, error) {
		header := &zip.FileHeader{Name: name, Method: method}
		if method == zip.Deflate {
			header.SetMode(0o644)
		}
		return zw.CreateHeader(header)
	}
	mime, _ := os.ReadFile(filepath.Join(tmpDir, "mimetype"))
	w, err := write("mimetype", zip.Store)
	if err != nil {
		f.Close()
		return err
	}
	if _, err := w.Write(mime); err != nil {
		f.Close()
		return err
	}
	err = filepath.Walk(tmpDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() || info.Name() == "mimetype" {
			return walkErr
		}
		rel, err := filepath.Rel(tmpDir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := write(filepath.ToSlash(rel), zip.Deflate)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(outPath)
	}
	return err
}

var (
	footnoteImgRE  = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	footnoteAltRE  = regexp.MustCompile(`(?is)\balt\s*=\s*("([^"]*)"|'([^']*)')`)
	footnoteAttrRE = regexp.MustCompile(`(?is)([^\s=<>]+)\s*=\s*("([^"]*)"|'([^']*)')`)
	cssURLRE       = regexp.MustCompile(`(?i)url\(\s*["']?([^)"']+)["']?\s*\)`)
)

// expandFootnoteImages turns WeRead's inline circled-note image into a real
// EPUB footnote link. The image's alt text is the note shown by the web
// reader; keeping the image alone loses that text on Kindle/KOReader.
func expandFootnoteImages(xhtml string) string {
	var notes []string
	n := 0
	xhtml = footnoteImgRE.ReplaceAllStringFunc(xhtml, func(tag string) string {
		lower := strings.ToLower(tag)
		// Some WeRead shards contain malformed bytes in the class name
		// (for example qqreader-f?otnote); match stable pieces instead.
		if !strings.Contains(lower, "qqreader") && !strings.Contains(lower, "/note") {
			return tag
		}
		note := ""
		if m := footnoteAltRE.FindStringSubmatch(tag); m != nil {
			note = strings.TrimSpace(html.UnescapeString(m[2] + m[3]))
		}
		if note == "" {
			// Some shards also corrupt the attribute name (ad?="...").
			// Pick the longest non-URL, non-class value instead.
			for _, a := range footnoteAttrRE.FindAllStringSubmatch(tag, -1) {
				v := strings.TrimSpace(html.UnescapeString(a[3] + a[4]))
				lv := strings.ToLower(v)
				if v == "" || strings.Contains(lv, "qqreader") ||
					strings.Contains(lv, "images/") || strings.HasPrefix(lv, "http") {
					continue
				}
				if len([]rune(v)) > len([]rune(note)) {
					note = v
				}
			}
		}
		if note == "" {
			return tag
		}
		n++
		notes = append(notes, fmt.Sprintf(`<li id="fn%d">%s <a class="fn-back" href="#fnref%d">↩</a></li>`, n, xmlEscape(note), n))
		return fmt.Sprintf(`<sup class="qqreader-footnote-ref"><a id="fnref%d" href="#fn%d">[注]</a></sup>`, n, n)
	})
	xhtml = badCSSLinkRE.ReplaceAllString(xhtml, "")
	if len(notes) == 0 {
		return xhtml
	}
	footnotes := `<div class="footnotes"><hr/><ol>` + strings.Join(notes, "") + `</ol></div>`
	if i := strings.LastIndex(xhtml, "</body>"); i >= 0 {
		return xhtml[:i] + footnotes + xhtml[i:]
	}
	return xhtml + footnotes
}

func rewriteCSSImages(css string, builder *chapterBuilder) string {
	return cssURLRE.ReplaceAllStringFunc(css, func(match string) string {
		m := cssURLRE.FindStringSubmatch(match)
		if m == nil {
			return match
		}
		ref := strings.TrimSpace(m[1])
		if strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "http") {
			return match
		}
		if href := builder.images[path.Base(ref)]; href != "" {
			return `url(../` + href + `)`
		}
		// Missing CSS backgrounds must not leave a dangling archive path.
		return "none"
	})
}

func xmlEscape(s string) string {
	return xmlReplacer.Replace(s)
}

var xmlReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func stringOr(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	s := fmt.Sprint(v)
	if s == "" || s == "<nil>" {
		return fallback
	}
	return s
}

package kpos

import (
	"bytes"
	"html"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
)

// Chapter is the minimal chapter shape needed to map a Kindle position.
type Chapter struct {
	Title string
	Href  string
	Text  string
}

// plainText extracts readable text using the same tokenizer rules as the
// EPUB chapter index. Kindle progress mapping needs identical normalization.
func plainText(data []byte) string {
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

// normText mirrors the app's note identity normalization: remove BOM and
// zero-width space, then strip all Unicode whitespace.
func normText(s string) string {
	s = strings.ReplaceAll(s, string(rune(0xFEFF)), "")
	s = strings.ReplaceAll(s, string(rune(0x200B)), "")
	return removeSpace(s)
}

func removeSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

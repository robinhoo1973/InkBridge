package epub

import (
	"strings"
	"unicode"
)

// normText removes BOM/zero-width space and all Unicode whitespace for
// chapter-text matching.
func normText(s string) string {
	s = strings.ReplaceAll(s, string(rune(0xFEFF)), "")
	s = strings.ReplaceAll(s, string(rune(0x200B)), "")
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

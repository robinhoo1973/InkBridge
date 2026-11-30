package util

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NormTitle mirrors Python unicodedata.normalize("NFKC", s).lower() with all
// whitespace removed. NFKC comes from the vendored golang.org/x/text module,
// pinned to the Unicode 15 tables that match the Python 3.10/3.12 oracle.
func NormTitle(s string) string {
	s = norm.NFKC.String(s)
	s = strings.ToLower(s)
	return removeSpace(s)
}

// NormText mirrors Python norm_text: remove BOM/zero-width space and all
// Unicode whitespace, then compare without normalization.
func NormText(s string) string {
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

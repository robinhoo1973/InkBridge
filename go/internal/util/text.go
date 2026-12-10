package util

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NormTitle mirrors NFKC normalization and lowercasing with all
// whitespace removed. NFKC comes from the vendored golang.org/x/text module,
// pinned to the Unicode 15 reference tables.
func NormTitle(s string) string {
	s = norm.NFKC.String(s)
	s = strings.ToLower(s)
	return RemoveSpace(s)
}

// NormText mirrors the reference norm_text: remove BOM/zero-width space and all
// Unicode whitespace, then compare without normalization.
func NormText(s string) string {
	s = strings.ReplaceAll(s, string(rune(0xFEFF)), "")
	s = strings.ReplaceAll(s, string(rune(0x200B)), "")
	return RemoveSpace(s)
}

// RemoveSpace strips all Unicode whitespace; shared by note and tombstone identity.
func RemoveSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

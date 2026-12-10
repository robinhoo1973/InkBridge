package epub

import "strings"

// EscapeXML escapes text inserted into generated XHTML.
func EscapeXML(s string) string {
	return xmlReplacer.Replace(s)
}

var xmlReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

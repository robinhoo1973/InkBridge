package kpos

import "testing"

func TestNormText(t *testing.T) {
	in := "\uFEFF a\u200B b\tc\n"
	if got := normText(in); got != "abc" {
		t.Fatalf("normText = %q", got)
	}
}

func TestPlainTextSkipsHeadAndScript(t *testing.T) {
	in := []byte(`<html><head><title>x</title></head><body><script>bad()</script><p>a&amp;b</p></body></html>`)
	if got := plainText(in); got != "a&b" {
		t.Fatalf("plainText = %q", got)
	}
}

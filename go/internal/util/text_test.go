package util

import "testing"

func TestNormTitle(t *testing.T) {
	cases := map[string]string{
		"Ａ Ｂ\tC":        "abc",
		"ﬁ":             "fi",
		"①":             "1",
		"Ⅸ":             "ix",
		"㍿":             "株式会社",
		"ｶﾞ":            "ガ",
		"㈱":             "(株)",
		"\u00a0A\u00a0": "a",
	}
	for in, want := range cases {
		if got := NormTitle(in); got != want {
			t.Fatalf("NormTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormText(t *testing.T) {
	in := "a" + string(rune(0x200B)) + "b c" + string(rune(0x3000)) + "d"
	if got, want := NormText(in), "abcd"; got != want {
		t.Fatalf("NormText = %q, want %q", got, want)
	}
}

package weread

import "testing"

func TestE(t *testing.T) {
	cases := map[string]string{
		"123":     "2023270027b202cb962a56f",
		"abc":     "900427206616263900156d7",
		"853992":  "617320d05d07e8617dad8dd",
		"hello世界": "e2c42d61668656c6c6fe4b896e7958c3fb",
	}
	for in, want := range cases {
		if got := E(in); got != want {
			t.Errorf("E(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSignAndSortedQuery(t *testing.T) {
	if got, want := Sign("a=1&b=2"), "2a0a2922"; got != want {
		t.Errorf("Sign = %q, want %q", got, want)
	}
	params := map[string]any{
		"b": "abc", "c": "123", "ct": 1712345678,
		"prevChapter": false, "r": 81, "sc": 1, "st": 0,
	}
	if got, want := SortedQuery(params), "b=abc&c=123&ct=1712345678&prevChapter=false&r=81&sc=1&st=0"; got != want {
		t.Errorf("SortedQuery = %q, want %q", got, want)
	}
}

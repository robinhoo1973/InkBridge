package omni

import "testing"

func TestBestChapter(t *testing.T) {
	chapters := []map[string]any{
		{"chapterUid": float64(1), "title": "第一章"},
		{"chapterUid": float64(2), "title": "第二章"},
	}
	ch := BestChapter("第一章", chapters)
	if ch == nil || chapterUID(ch) != 1 {
		t.Fatalf("chapter = %#v", ch)
	}
}

func TestQueryEscape(t *testing.T) {
	if got := queryEscape("a b~c"); got != "a+b~c" {
		t.Fatalf("queryEscape = %q", got)
	}
}

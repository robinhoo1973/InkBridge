package clippings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestStableKeyMatchesReference(t *testing.T) {
	loc, end := 10, 12
	c := &Clipping{
		ClipTitle: "书名", ClipAuthor: "作者", Kind: "highlight",
		Location: &loc, LocationEnd: &end,
		Text: "高亮内容", Added: "Added on Today", Note: "笔记",
	}
	if got, want := c.StableKey(), "72e482075299ae72c6813200dca1f20606c27497"; got != want {
		t.Fatalf("StableKey = %s, want %s", got, want)
	}
	loc2, end2 := 1, 2
	c2 := &Clipping{
		ClipTitle: `书"名`, ClipAuthor: "作者", Kind: "highlight",
		Location: &loc2, LocationEnd: &end2,
		Text: "a\\b\nc", Added: "Added on X", Note: `n"o`,
	}
	if got, want := c2.StableKey(), "38db32e710a99c961037b710e2c6df36f41663e8"; got != want {
		t.Fatalf("escaped StableKey = %s, want %s", got, want)
	}
}

func TestReadGroupAndPair(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "My Clippings.txt")
	text := "书名 (作者甲)\r\n- 您的位置 #10-12 | 添加于 2026-11-20\r\n高亮内容\r\n==========\r\n" +
		"书名 (作者乙)\r\n- 您的位置 #20 | 添加于 2026-11-20\r\n另一条\r\n==========\r\n" +
		"书名 (作者甲)\r\n- 您的位置 #11 | 您的笔记 | 添加于 2026-11-20\r\n笔记内容\r\n==========\r\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	groups := GroupAndPair(items)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if len(groups[0].Items) != 1 || groups[0].Items[0].Note != "笔记内容" {
		t.Fatalf("group 0 = %#v", groups[0].Items)
	}
	if len(groups[1].Items) != 1 || groups[1].Items[0].Note != "" {
		t.Fatalf("group 1 = %#v", groups[1].Items)
	}
}

func TestMatchGroupToBook(t *testing.T) {
	books := []*model.Book{
		{BookID: "1", Title: "三体", Author: "刘慈欣"},
		{BookID: "2", Title: "三体II", Author: "刘慈欣"},
	}
	if got := MatchGroupToBook(books, "三体", ""); got == nil || got.BookID != "1" {
		t.Fatalf("exact match = %#v", got)
	}
	if got := MatchGroupToBook(books, "三体II", ""); got == nil || got.BookID != "2" {
		t.Fatalf("exact long match = %#v", got)
	}
	if got := MatchGroupToBook(books, "三体", "刘慈欣"); got == nil || got.BookID != "1" {
		t.Fatalf("author match = %#v", got)
	}
}

func TestSequenceRatio(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"三体", "三体II", 2.0 / 3.0},
		{"abc", "abd", 2.0 / 3.0},
		{"书名", "书名", 1},
		{"活着", "活着吧", 0.8},
		{strings.Repeat("x", 250), strings.Repeat("x", 250), 1},
	}
	for _, c := range cases {
		got := SequenceRatio([]rune(c.a), []rune(c.b))
		if diff := got - c.want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("ratio(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

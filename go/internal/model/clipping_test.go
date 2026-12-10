package model

import (
	"testing"

	"github.com/robinhoo1973/go-kindle/clippings"
)

func TestClippingStableKeyParity(t *testing.T) {
	loc, end := 10, 12
	cases := []*Clipping{
		{ClipTitle: "书名", Kind: "highlight", Text: "高亮内容", Added: "Added on Today", Note: "笔记", Location: &loc, LocationEnd: &end},
		{ClipTitle: `书"名`, Kind: "note", Text: "a\\b\nc", Added: "Added on X", Note: `n"o`},
		{ClipTitle: "书名", Kind: "bookmark", Text: "x"},
	}
	for _, c := range cases {
		foreign := &clippings.Clipping{
			ClipTitle: c.ClipTitle, ClipAuthor: c.ClipAuthor, Kind: c.Kind,
			Location: c.Location, LocationEnd: c.LocationEnd,
			Text: c.Text, Added: c.Added, Note: c.Note,
		}
		if got, want := c.StableKey(), foreign.StableKey(); got != want {
			t.Fatalf("StableKey mismatch for %#v: %s != %s", c, got, want)
		}
	}
}

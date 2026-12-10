package model

import "testing"

func TestPublicNoteCountsSplitsHotAndFriend(t *testing.T) {
	anns := []Annotation{
		{Visibility: "public", SourceKind: "bestbookmark"},
		{Visibility: "public", SourceKind: "thought"},
		{Visibility: "public", SourceKind: "review"},
		{Visibility: "public", SourceKind: "future-kind"},
		{Visibility: "", IsMine: false, SourceKind: "bestbookmark"},
		{Visibility: "", IsMine: false, SourceKind: ""},
		{Visibility: "", IsMine: true, SourceKind: "bestbookmark"},
		{Visibility: "mine", IsMine: true, SourceKind: "bestbookmark"},
	}
	hot, friend := PublicNoteCounts(anns)
	if hot != 2 || friend != 4 {
		t.Fatalf("PublicNoteCounts = hot=%d friend=%d, want 2/4", hot, friend)
	}
	if hot, friend := PublicNoteCounts(nil); hot != 0 || friend != 0 {
		t.Fatalf("empty counts = %d/%d", hot, friend)
	}
}

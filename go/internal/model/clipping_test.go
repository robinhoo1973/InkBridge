package model

import "testing"

// TestClippingStableKey pins the persisted ledger key format. These hashes
// must never change: existing ledgers key entries by them.
func TestClippingStableKey(t *testing.T) {
	loc, end := 10, 12
	cases := []struct {
		name string
		clip Clipping
		want string
	}{
		{
			name: "highlight",
			clip: Clipping{ClipTitle: "书名", Kind: "highlight", Text: "高亮内容", Added: "Added on Today", Note: "笔记", Location: &loc, LocationEnd: &end},
			want: "72e482075299ae72c6813200dca1f20606c27497",
		},
		{
			name: "escaped",
			clip: Clipping{ClipTitle: `书"名`, Kind: "note", Text: "a\\b\nc", Added: "Added on X", Note: `n"o`},
			want: "1aa2a2fafe1caa3dc5697997e713f02efdadc60b",
		},
		{
			name: "bookmark",
			clip: Clipping{ClipTitle: "书名", Kind: "bookmark", Text: "x"},
			want: "58483a6ed70bc38d3a1bcc2f6984bf873fbc64bf",
		},
	}
	for _, tc := range cases {
		if got := tc.clip.StableKey(); got != tc.want {
			t.Errorf("%s: StableKey = %s, want %s", tc.name, got, tc.want)
		}
	}
}

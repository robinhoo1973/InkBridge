package model

// Annotation is one WeRead highlight or private thought pulled from the web
// reader. Kindle clippings remain model.Clipping; this type is the read-only
// cloud side of the notes model.
type Annotation struct {
	Key          string `json:"key"`
	BookID       string `json:"book_id"`
	Source       string `json:"source"` // weread
	Kind         string `json:"kind"`   // highlight | note
	RemoteID     string `json:"remote_id"`
	ChapterUID   int    `json:"chapter_uid"`
	ChapterTitle string `json:"chapter_title"`
	Range        string `json:"range"`
	Text         string `json:"text"`
	Note         string `json:"note"`
	CreatedAt    int64  `json:"created_at"`
	IsMine       bool   `json:"is_mine"`

	// Visibility separates the current account's notes from public WeRead
	// content. Legacy cache entries leave it empty and are mine.
	Visibility string `json:"visibility,omitempty"` // mine | public
	Author     string `json:"author,omitempty"`
	AuthorID   string `json:"author_id,omitempty"`
	SourceKind string `json:"source_kind,omitempty"` // bestbookmark | thought | review
	Likes      int    `json:"likes,omitempty"`
	Users      int    `json:"users,omitempty"`
	Star       int    `json:"star,omitempty"`
}

// IsPublic reports whether the note belongs to another WeRead reader. Missing
// visibility on legacy entries is treated as mine when IsMine is set.
func (a Annotation) IsPublic() bool {
	return a.Visibility == "public" || !a.IsMine
}

// PublicNoteCounts splits public annotations into popular highlights
// (bestbookmark) and all other friend content. Unknown source kinds count as
// friend content; non-public annotations are ignored.
func PublicNoteCounts(anns []Annotation) (hot, friend int) {
	for _, a := range anns {
		if !a.IsPublic() {
			continue
		}
		if a.SourceKind == "bestbookmark" {
			hot++
		} else {
			friend++
		}
	}
	return hot, friend
}

// Uploadable is the single whitelist for anything that may be written back to
// the current WeRead account. Public notes are never uploadable.
func (a Annotation) Uploadable() bool {
	return a.IsMine && a.Visibility != "public"
}

// OwnerLabel is the short label shown in the notes panel and exported notes.
func (a Annotation) OwnerLabel() string {
	if !a.IsPublic() {
		return "我的"
	}
	if a.Author != "" {
		return "书友 · " + a.Author
	}
	return "书友公开"
}

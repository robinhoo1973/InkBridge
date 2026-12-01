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
}

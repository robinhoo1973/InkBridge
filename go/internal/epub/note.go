package epub

// Note is the local EPUB builder's neutral note shape. The app converts
// model.Annotation at the service boundary so this package stays independent
// of the WeRead model.
type Note struct {
	Key          string
	Kind         string
	ChapterTitle string
	Range        string
	Text         string
	Note         string
	IsMine       bool

	Visibility string // mine | public
	Author     string
	SourceKind string // bestbookmark | thought | review
	Likes      int
	Users      int
	Star       int
}

// IsPublic reports whether the note belongs to another WeRead reader.
func (n Note) IsPublic() bool {
	return n.Visibility == "public" || !n.IsMine
}

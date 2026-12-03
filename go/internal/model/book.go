package model

// Book is the subset of the Python Book model needed by the ported core.
// Download/conversion fields can be added as those modules are ported.
type Book struct {
	BookID   string
	Title    string
	Author   string
	EPUBPath string
	Staged   string
	Shelf    string
	// LocalAZW3 is computed by the catalog scan (Shelf or staged file exists).
	// GUI cards use it instead of stat-ing every file on every search/redraw.
	LocalAZW3 bool
	CacheDir  string
	CoverURL  string
	Source    string
	Status    string

	NotesCount       int
	WereadNotes      int
	PublicNotes      int
	LocalNotes       int
	LocalPublicNotes int
	NewNotes         []*Clipping
	InWeRead         bool
	OnKOReader       bool
	Stale            bool
	NotesOutOfSync   bool
	Format           string

	ReadingProgress int
	ReadingUpdated  int64
}

package model

// Book is the subset of the book model needed by the core.
// Download/conversion fields can be added as those modules are ported.
type Book struct {
	BookID   string
	Title    string
	Author   string
	EPUBPath string
	Staged   string
	Shelf    string
	// AliasPaths lists files with the same base title plus a long ASIN-like
	// suffix (Title_<ASIN>.azw3). They are displayed as a warning only; the
	// delete action must never remove them automatically.
	AliasPaths []string
	// LocalAZW3 is computed by the catalog scan (Shelf or staged file exists).
	// GUI cards use it instead of stat-ing every file on every search/redraw.
	LocalAZW3 bool
	CacheDir  string
	CoverURL  string
	Source    string
	Status    string

	NotesCount  int
	WereadNotes int
	// PublicNotes is the total public-note count used by sync/freshness.
	// HotNotes and FriendNotes are the UI breakdown.
	PublicNotes      int
	HotNotes         int
	FriendNotes      int
	LocalNotes       int
	LocalPublicNotes int
	// LocalHotNotes/LocalFriendNotes are the split counts embedded in the
	// last local build. -1 means the legacy metadata has no split value.
	LocalHotNotes    int
	LocalFriendNotes int
	// PublicCached means a public-notes pull completed at least once, even if
	// the result was empty. planSync uses it to fetch new books exactly once.
	PublicCached   bool
	NewNotes       []*Clipping
	InWeRead       bool
	OnUSBCache     bool
	Stale          bool
	NotesOutOfSync bool
	// NoteCountsUnknown is set only when a note-cache read failed. The zero
	// value means known, so book literals and tests outside Catalog stay valid.
	NoteCountsUnknown bool `json:"-"`
	Format            string

	// Transport is the active delivery path ("usb" or "cloud"). CloudSKU and
	// CloudState describe the Amazon Send to Kindle copy even after a merge.
	Transport  Transport
	CloudSKU   string
	CloudPath  string
	CloudState DeliveryState

	ReadingProgress int
	ReadingUpdated  int64

	// LocalReadingProgress is the locally computed Kindle position (0-100),
	// kept separate from the WeRead cloud progress above. -1 means no local
	// position cache entry; LocalReadingUpdated is the cache timestamp.
	LocalReadingProgress int
	LocalReadingUpdated  int64
}

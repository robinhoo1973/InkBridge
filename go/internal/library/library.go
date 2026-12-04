package library

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

const (
	DefaultCacheSubdir = "koreader/weread/cache"
	DefaultClipName    = "My Clippings.txt"
)

// Config holds the state/staging paths used by the Python globals.
type Config struct {
	StateDir string
	StageDir string
	CacheDir string
	ClipName string
}

func DefaultConfig(stateDir string) Config {
	return Config{
		StateDir: stateDir,
		StageDir: filepath.Join(stateDir, "azw3"),
		CacheDir: DefaultCacheSubdir,
		ClipName: DefaultClipName,
	}
}

// ScanBooks mirrors scan_books.
func ScanBooks(root string, stateData map[string]any, cfg Config) []*model.Book {
	bookState := map[string]any{}
	if v, ok := stateData["books"].(map[string]any); ok {
		bookState = v
	}
	var books []*model.Book
	// The Go runtime writes EPUB metadata under <state>/epub/<bookID>. The
	// Kindle's koreader/weread/cache tree is a legacy Python cache and can be
	// stale; it must only fill books the current state cache does not have.
	piRoot := filepath.Join(cfg.StateDir, "epub")
	preferred := map[string]bool{}
	if entries, err := os.ReadDir(piRoot); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				preferred[entry.Name()] = true
			}
		}
	}
	cache := filepath.Join(root, filepath.FromSlash(cfg.CacheDir))
	if entries, err := os.ReadDir(cache); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || preferred[entry.Name()] {
				continue
			}
			dir := filepath.Join(cache, entry.Name())
			// ReadDir + suffix avoids filepath.Glob treating '[' '?' '*' in the
			// cached directory path as pattern syntax.
			var epubs []string
			if files, err := os.ReadDir(dir); err == nil {
				for _, f := range files {
					if !f.IsDir() && strings.HasSuffix(f.Name(), " - full.epub") {
						epubs = append(epubs, filepath.Join(dir, f.Name()))
					}
				}
				sort.Strings(epubs)
			}
			metaf := filepath.Join(dir, "metadata.json")
			meta := state.Load(metaf, map[string]any{})
			epub := ""
			if len(epubs) > 0 {
				epub = epubs[0]
			}
			title := asString(meta["title"])
			if title == "" && epub != "" {
				title = strings.TrimSuffix(filepath.Base(epub), " - full.epub")
			}
			if title == "" {
				continue
			}
			author := asString(meta["author"])
			bid := asString(meta["book_id"])
			if bid == "" {
				bid = entry.Name()
			}
			shelf := filepath.Join(root, "documents", convert.FatName(title)+".azw3")
			b := &model.Book{
				BookID: bid, Title: title, Author: author, EPUBPath: epub,
				CacheDir: dir, Staged: filepath.Join(cfg.StageDir, bid+".azw3"),
				Shelf: existing(shelf), CoverURL: firstString(meta, "coverUrl", "cover"),
				Source: "local", Format: "azw3",
			}
			b.LocalAZW3 = (b.Shelf != "" && fileNonEmpty(b.Shelf)) || fileNonEmpty(b.Staged)
			entryState, _ := bookState[bid].(map[string]any)
			if b.EPUBPath == "" {
				applyNoEPUBStatus(b, entryState)
			} else {
				applyStale(b, entryState)
			}
			applyGeneratorVersion(b, meta)
			applyNoteMismatch(b, meta, cfg.StateDir)
			b.PublicNotes = publicNoteCount(cfg.StateDir, b.BookID)
			b.LocalNotes = metaInt(meta, "my_notes")
			b.LocalPublicNotes = metaInt(meta, "public_notes")
			books = append(books, b)
		}
	}
	// Pi-downloaded EPUBs outside the Kindle cache.
	known := map[string]bool{}
	for _, b := range books {
		known[b.BookID] = true
	}
	if entries, err := os.ReadDir(piRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || known[entry.Name()] {
				continue
			}
			dir := filepath.Join(piRoot, entry.Name())
			var epubs []string
			if files, err := os.ReadDir(dir); err == nil {
				for _, f := range files {
					if !f.IsDir() && strings.HasSuffix(f.Name(), " - full.epub") {
						epubs = append(epubs, filepath.Join(dir, f.Name()))
					}
				}
				sort.Strings(epubs)
			}
			meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
			epub := ""
			if len(epubs) > 0 {
				epub = epubs[0]
			}
			title := asString(meta["title"])
			if title == "" && epub != "" {
				title = strings.TrimSuffix(strings.TrimSuffix(filepath.Base(epub), " - full.epub"), ".epub")
			}
			if title == "" {
				continue
			}
			shelf := filepath.Join(root, "documents", convert.FatName(title)+".azw3")
			b := &model.Book{
				BookID: entry.Name(), Title: title, Author: asString(meta["author"]), EPUBPath: epub, CacheDir: dir,
				Staged: filepath.Join(cfg.StageDir, entry.Name()+".azw3"),
				Shelf:  existing(shelf), Source: "local", Format: "azw3",
				CoverURL: firstString(meta, "coverUrl", "cover"),
			}
			b.LocalAZW3 = (b.Shelf != "" && fileNonEmpty(b.Shelf)) || fileNonEmpty(b.Staged)
			entryState, _ := bookState[entry.Name()].(map[string]any)
			if b.EPUBPath == "" {
				applyNoEPUBStatus(b, entryState)
			} else {
				applyStale(b, entryState)
			}
			applyGeneratorVersion(b, meta)
			applyNoteMismatch(b, meta, cfg.StateDir)
			b.PublicNotes = publicNoteCount(cfg.StateDir, b.BookID)
			b.LocalNotes = metaInt(meta, "my_notes")
			b.LocalPublicNotes = metaInt(meta, "public_notes")
			books = append(books, b)
		}
	}
	attachKindleAliases(root, books)
	return books
}

// attachKindleAliases records files whose base title matches a catalog book
// but whose filename carries a long ASIN-like suffix. They are read-only
// warnings; the app must not treat or delete them as its own AZW3.
func attachKindleAliases(root string, books []*model.Book) {
	index := kindleAliasIndex(root)
	if len(index) == 0 {
		return
	}
	for _, b := range books {
		if paths := index[aliasTitleKey(b.Title)]; len(paths) > 0 {
			b.AliasPaths = append([]string(nil), paths...)
		}
	}
}

func kindleAliasIndex(root string) map[string][]string {
	docs := filepath.Join(root, "documents")
	entries, err := os.ReadDir(docs)
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		stem, ext := splitExt(entry.Name())
		switch strings.ToLower(ext) {
		case ".azw3", ".azw", ".kfx", ".mobi", ".epub":
		default:
			continue
		}
		base, ok := splitASINSuffix(stem)
		if !ok {
			continue
		}
		out[aliasTitleKey(base)] = append(out[aliasTitleKey(base)], filepath.Join(docs, entry.Name()))
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

func aliasTitleKey(title string) string {
	return strings.ToLower(strings.TrimSpace(convert.FatName(title)))
}

func splitExt(name string) (string, string) {
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext), ext
}

// splitASINSuffix recognizes the "_<ASIN>" suffix Amazon uses for
// store/downloaded files. It requires 10 chars (ASIN) or a long 20+ hash so a
// normal title with an underscore is not misclassified.
func splitASINSuffix(stem string) (string, bool) {
	i := strings.LastIndexByte(stem, '_')
	if i <= 0 {
		return "", false
	}
	n := len(stem) - i - 1
	// Amazon ASINs are 10 chars; Kindle content hashes are 20–32. Accept both,
	// but not arbitrary short underscore words.
	if n != 10 && n < 20 {
		return "", false
	}
	for _, r := range stem[i+1:] {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return "", false
		}
	}
	return stem[:i], true
}

// applyNoteMismatch marks the book when its generated files were built with
// different note counts than the current caches. Pulling notes never rewrites
// the baseline; only a rebuild does.
func applyNoteMismatch(b *model.Book, meta map[string]any, stateDir string) {
	if stateDir == "" || len(meta) == 0 {
		return
	}
	mine, err := annotations.Load(stateDir, b.BookID)
	if err != nil {
		return
	}
	public, err := annotations.LoadPublic(stateDir, b.BookID)
	if err != nil {
		return
	}
	builtMine := intValue(meta["my_notes"])
	builtPublic := intValue(meta["public_notes"])
	publicChanged := builtPublic == nil || *builtPublic != int64(len(public))
	// Compare with != rather than >: deleted cloud notes still change the
	// inline appendix, and service.Catalog already uses inequality. Keeping
	// the rules aligned stops --list/--convert from calling a book current
	// while the GUI shows 有更新.
	mineChanged := builtMine == nil || len(mine) != int(*builtMine)
	b.NotesOutOfSync = publicChanged || mineChanged
	if b.NotesOutOfSync {
		// Inline notes live in the main AZW3, so note changes require a
		// rebuild (using the cached base EPUB, not a chapter re-download).
		b.Stale = true
		b.Status = "有更新"
	}
}

func metaInt(meta map[string]any, key string) int {
	if v := intValue(meta[key]); v != nil {
		return int(*v)
	}
	return 0
}

func publicNoteCount(stateDir, bookID string) int {
	if stateDir == "" || bookID == "" {
		return 0
	}
	anns, err := annotations.LoadPublic(stateDir, bookID)
	if err != nil {
		return 0
	}
	return len(anns)
}

func applyNoEPUBStatus(b *model.Book, entry map[string]any) {
	switch {
	case b.Shelf != "":
		b.Status = "已入书架"
	case fileExists(b.Staged):
		b.Status = "已转换待复制"
	default:
		b.Status = "未下载"
	}
	_ = entry
}

func applyGeneratorVersion(b *model.Book, meta map[string]any) {
	v := intValue(meta["generator_version"])
	if v == nil || *v != int64(epub.GeneratorVersion) {
		b.Stale = true
		b.Status = "有更新"
	}
}

func applyStale(b *model.Book, entry map[string]any) {
	epubInfo, err := os.Stat(b.EPUBPath)
	if err != nil {
		return
	}
	recorded := intValue(entry["epub_size"])
	recordedMtime := intValue(entry["epub_mtime"])
	recordedShelf := intValue(entry["shelf_size"])
	var shelfSize int64
	if b.Shelf != "" {
		if info, err := os.Stat(b.Shelf); err == nil {
			shelfSize = info.Size()
		}
	}
	epubChanged := (recorded != nil && *recorded != epubInfo.Size()) ||
		(recordedMtime != nil && *recordedMtime != epubInfo.ModTime().Unix())
	shelfChanged := recordedShelf != nil && shelfSize > 0 && *recordedShelf != shelfSize
	stagedOutdated := false
	if recorded == nil && recordedMtime == nil {
		if info, err := os.Stat(b.Staged); err == nil && info.ModTime().Before(epubInfo.ModTime()) {
			stagedOutdated = true
		}
	}
	b.Stale = epubChanged || shelfChanged || stagedOutdated
	switch {
	case b.Shelf != "" && !b.Stale:
		b.Status = "已入书架"
	case b.Stale:
		b.Status = "有更新"
	case fileExists(b.Staged):
		b.Status = "已转换待复制"
	default:
		b.Status = "待转换"
	}
}

func AttachNotes(books []*model.Book, clips []*clippings.Clipping, ledger map[string]any) {
	groups := clippings.GroupAndPair(clips)
	matched := map[string][]*model.Clipping{}
	for _, group := range groups {
		b := clippings.MatchGroupToBook(books, group.Title, group.Author)
		if b != nil {
			matched[b.BookID] = append(matched[b.BookID], group.Items...)
		}
	}
	seen := map[string]any{}
	if v, ok := ledger["annotations"].(map[string]any); ok {
		seen = v
	}
	for _, b := range books {
		items := matched[b.BookID]
		if len(items) == 0 {
			continue
		}
		b.NotesCount = len(items)
		b.NewNotes = nil
		for _, c := range items {
			key := c.StableKey()
			if _, ok := seen[key]; ok {
				continue
			}
			if _, ok := seen[b.BookID+":"+key]; ok {
				continue
			}
			b.NewNotes = append(b.NewNotes, c)
		}
	}
}

// RefreshLibrary mirrors refresh_library.
func RefreshLibrary(root string, stateData, ledger map[string]any, session *weread.Session, cfg Config, withRemote bool) ([]*model.Book, []*model.Book, []*clippings.Clipping, error) {
	books := ScanBooks(root, stateData, cfg)
	clipPath := filepath.Join(root, "documents", cfg.ClipName)
	clips, _ := clippings.ReadFile(clipPath)
	AttachNotes(books, clips, ledger)
	var remote []*model.Book
	var fetchErr error
	if session != nil && withRemote {
		if shelf, err := weread.FetchShelfBooks(session); err != nil {
			fetchErr = err
		} else {
			ids := map[string]bool{}
			covers := map[string]string{}
			shelfByID := map[string]*model.Book{}
			local := map[string]bool{}
			for _, b := range shelf {
				ids[b.BookID] = true
				covers[b.BookID] = b.CoverURL
				shelfByID[b.BookID] = b
			}
			for _, b := range books {
				local[b.BookID] = true
				b.InWeRead = ids[b.BookID]
				if b.CoverURL == "" {
					b.CoverURL = covers[b.BookID]
				}
				// buildCatalog only sees shelf-only books, so copy the read-only
				// progress here for books that also have a local cache.
				if r := shelfByID[b.BookID]; r != nil && (r.ReadingProgress > 0 || r.ReadingUpdated > 0) {
					b.ReadingProgress, b.ReadingUpdated = r.ReadingProgress, r.ReadingUpdated
				}
			}
			for _, b := range shelf {
				if !local[b.BookID] {
					remote = append(remote, b)
				}
			}
		}
	}
	return books, remote, clips, fetchErr
}

// BuildCatalog merges remote, KOReader and Kindle views.
func BuildCatalog(root string, local, remote []*model.Book, cfg Config) []*model.Book {
	byID := map[string]*model.Book{}
	for _, b := range local {
		byID[b.BookID] = b
	}
	// The Kindle file is named after FatName(title), so count collisions by
	// that on-disk name across local and remote books. Raw-title or
	// remote-only counting still lets a book adopt another book's AZW3.
	titleKey := func(title string) string {
		return strings.ToLower(strings.TrimSpace(convert.FatName(title)))
	}
	titleCount := map[string]int{}
	for _, b := range local {
		titleCount[titleKey(b.Title)]++
	}
	for _, r := range remote {
		titleCount[titleKey(r.Title)]++
	}
	var out []*model.Book
	for _, r := range remote {
		if b := byID[r.BookID]; b != nil {
			delete(byID, r.BookID)
			b.InWeRead = true
			if b.CoverURL == "" {
				b.CoverURL = r.CoverURL
			}
			if r.ReadingProgress > 0 || r.ReadingUpdated > 0 {
				b.ReadingProgress, b.ReadingUpdated = r.ReadingProgress, r.ReadingUpdated
			}
			out = append(out, b)
			continue
		}
		r.InWeRead = true
		r.Staged = filepath.Join(cfg.StageDir, r.BookID+".azw3")
		shelf := filepath.Join(root, "documents", convert.FatName(r.Title)+".azw3")
		// A title is not a stable book identity. If two remote books share a
		// title, do not guess that either owns the Kindle file; wait for an
		// ID-matched local cache instead.
		if titleCount[titleKey(r.Title)] == 1 && fileExists(shelf) {
			r.Shelf = shelf
			r.Status = "已入书架"
		} else if fileExists(r.Staged) {
			r.Status = "已转换待复制"
		}
		r.LocalAZW3 = (r.Shelf != "" && fileNonEmpty(r.Shelf)) || fileNonEmpty(r.Staged)
		out = append(out, r)
	}
	for _, b := range local {
		if byID[b.BookID] == b {
			out = append(out, b)
		}
	}
	attachKindleAliases(root, out)
	// Keep a stable title order across refreshes. Without this, removing a
	// device copy changes merge order and the grid appears to reshuffle.
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out
}

func existing(path string) string {
	if fileExists(path) {
		return path
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// fileNonEmpty rejects interrupted 0-byte conversions, which must not present
// as a downloaded AZW3.
func fileNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if s == "<nil>" {
		return ""
	}
	return strings.TrimSpace(s)
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if s, ok := m[key].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func intValue(v any) *int64 {
	switch x := v.(type) {
	case float64:
		n := int64(x)
		return &n
	case int64:
		n := x
		return &n
	case int:
		n := int64(x)
		return &n
	case string:
		if n, err := strconv.ParseInt(x, 10, 64); err == nil {
			return &n
		}
	}
	return nil
}

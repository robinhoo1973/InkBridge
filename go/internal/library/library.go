package library

import (
	"fmt"
	"io"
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

// Config holds the state and staging paths.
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
	// Catalog scans are read-only. Destructive cleanup (orphan .sdr and stale
	// partials) belongs to explicit maintenance/abandon actions; running it
	// here deleted device files under --list/--dry-run and could race an
	// in-flight Amazon download.
	bookState := map[string]any{}
	if v, ok := stateData["books"].(map[string]any); ok {
		bookState = v
	}
	var books []*model.Book
	// The Go runtime writes EPUB metadata under <state>/epub/<bookID>. The
	// Kindle's older weread cache tree can be stale; it must only fill books
	// the current state cache does not have.
	piRoot := filepath.Join(cfg.StateDir, "epub")
	preferred := map[string]bool{}
	if entries, err := os.ReadDir(piRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			// only a completed state cache may shadow the older Kindle cache.
			// A failed download can leave an empty <state>/epub/<id> directory,
			// but older downloads have no metadata.json. A full EPUB proves the
			// cache is usable; base.epub alone does not, because the piRoot scan
			// below cannot derive a title from it and would drop the book after
			// the older cache was already skipped.
			dir := filepath.Join(piRoot, entry.Name())
			complete := fileExists(filepath.Join(dir, "metadata.json"))
			if !complete {
				if files, err := os.ReadDir(dir); err == nil {
					for _, f := range files {
						if f.IsDir() {
							continue
						}
						name := f.Name()
						if !strings.HasSuffix(name, " - full.epub") {
							continue
						}
						if info, err := f.Info(); err == nil && info.Size() > 0 {
							complete = true
							break
						}
					}
				}
			}
			if complete {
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
			total, hot, friend, known := publicNoteCounts(cfg.StateDir, b.BookID)
			b.PublicNotes, b.HotNotes, b.FriendNotes = total, hot, friend
			b.NoteCountsUnknown = b.NoteCountsUnknown || !known
			b.LocalNotes = metaInt(meta, "my_notes")
			b.LocalPublicNotes = metaInt(meta, "public_notes")
			b.LocalHotNotes = metaIntDefault(meta, "hot_notes", -1)
			b.LocalFriendNotes = metaIntDefault(meta, "friend_notes", -1)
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
			total, hot, friend, known := publicNoteCounts(cfg.StateDir, b.BookID)
			b.PublicNotes, b.HotNotes, b.FriendNotes = total, hot, friend
			b.NoteCountsUnknown = b.NoteCountsUnknown || !known
			b.LocalNotes = metaInt(meta, "my_notes")
			b.LocalPublicNotes = metaInt(meta, "public_notes")
			b.LocalHotNotes = metaIntDefault(meta, "hot_notes", -1)
			b.LocalFriendNotes = metaIntDefault(meta, "friend_notes", -1)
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
	// A title is not a stable book identity. When several catalog books share
	// the same on-disk name, an ASIN-suffixed file cannot be attributed to one
	// of them; attaching it to all of them made USB eligibility treat another
	// book's cloud copy as this book's own and DeleteKindle delete it.
	titleCount := make(map[string]int, len(books))
	for _, b := range books {
		if b != nil {
			titleCount[aliasTitleKey(b.Title)]++
		}
	}
	for _, b := range books {
		if b == nil {
			continue
		}
		// Recompute from scratch: BuildCatalog calls this again with the merged
		// local+remote set, and an earlier pass may have attached an ambiguous
		// alias that this pass must drop.
		b.AliasPaths = nil
		if titleCount[aliasTitleKey(b.Title)] != 1 {
			continue
		}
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
	suffix := strings.ToUpper(stem[i+1:])
	// Amazon ASINs are 10 chars; Kindle content hashes are 20–32. Accept both,
	// but not arbitrary short underscore words.
	if len(suffix) != 10 && len(suffix) < 20 {
		return "", false
	}
	for _, r := range suffix {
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
	if hash, _ := meta["note_hash"].(string); hash != "" {
		// New builds carry an account-scoped content hash verified by
		// service.Catalog. The legacy JSON cache has no account field, so it
		// must not mark a book stale from another account's notes.
		return
	}
	mine, err := annotations.Load(stateDir, b.BookID)
	if err != nil {
		b.NoteCountsUnknown = true
		return
	}
	public, err := annotations.LoadPublic(stateDir, b.BookID)
	if err != nil {
		b.NoteCountsUnknown = true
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

func metaIntDefault(meta map[string]any, key string, def int) int {
	if v := intValue(meta[key]); v != nil {
		return int(*v)
	}
	return def
}

func publicNoteCounts(stateDir, bookID string) (total, hot, friend int, known bool) {
	if stateDir == "" || bookID == "" {
		return 0, 0, 0, false
	}
	anns, err := annotations.LoadPublic(stateDir, bookID)
	if err != nil {
		return 0, 0, 0, false
	}
	hot, friend = model.PublicNoteCounts(anns)
	return len(anns), hot, friend, true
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

// BuildCatalog merges remote, USB cache and Kindle views.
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
		r.LocalHotNotes, r.LocalFriendNotes = -1, -1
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

// CleanupOrphanSidecars removes .sdr directories that no longer have a
// sibling content file with the same stem. It walks nested sidecars too, so a
// stale cloud-named directory left inside a valid USB sidecar is removed.
func CleanupOrphanSidecars(root string) ([]string, error) {
	if root == "" {
		return nil, nil
	}
	docs := filepath.Join(root, "documents")
	info, err := os.Stat(docs)
	if err != nil || !info.IsDir() {
		return nil, nil
	}
	var orphans []string
	var removed []string
	err = filepath.WalkDir(docs, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".sdr") {
			return nil
		}
		stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if isNestedSidecar(docs, path) {
			// A nested sidecar with the same name as its parent is the normal
			// KFX layout. A differently named nested directory is a leftover
			// from an old cloud alias: flatten its position files into the
			// retained sidecar, then remove the stale directory.
			parent := filepath.Dir(path)
			if strings.EqualFold(sidecarStem(parent), stem) {
				return nil
			}
			if hasSidecarData(path) {
				if err := flattenSidecar(path, parent); err == nil {
					removed = append(removed, path)
					return filepath.SkipDir
				}
				return nil
			}
		} else if hasSidecarContent(filepath.Dir(path), stem) {
			return nil
		}
		orphans = append(orphans, path)
		// Do not descend into a directory that is about to be removed.
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(orphans, func(i, j int) bool {
		return len(orphans[i]) > len(orphans[j])
	})
	var firstErr error
	for _, path := range orphans {
		if err := os.RemoveAll(path); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed = append(removed, path)
	}
	return removed, firstErr
}

// isNestedSidecar reports whether path is inside another .sdr directory.
func sidecarStem(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func isNestedSidecar(docs, path string) bool {
	rel, err := filepath.Rel(docs, path)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(os.PathSeparator))
	for _, part := range parts[:max(0, len(parts)-1)] {
		if strings.EqualFold(filepath.Ext(part), ".sdr") {
			return true
		}
	}
	return false
}

// flattenSidecar moves nested position files into the retained sidecar. It
// leaves the parent's newer file when names collide.
func flattenSidecar(src, dst string) error {
	// Stage the whole nested tree first. A partial copy must never delete the
	// source; the parent sidecar is still the only copy until every staged
	// file has been merged.
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".inkbridge-flatten-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		out := filepath.Join(tmp, rel)
		if entry.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return copySidecarFile(path, out)
	}); err != nil {
		return err
	}
	if err := filepath.WalkDir(tmp, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(tmp, path)
		if err != nil {
			return err
		}
		return copySidecarFile(path, filepath.Join(dst, rel))
	}); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copySidecarFile(src, dst string) error {
	si, err := os.Stat(src)
	if err != nil {
		return err
	}
	if di, err := os.Stat(dst); err == nil && !si.ModTime().After(di.ModTime()) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".part-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Go uses MoveFileEx(MOVEFILE_REPLACE_EXISTING) on Windows, so Rename
		// already replaces an existing sidecar. Removing dst first would lose
		// it if the retry failed.
		_ = os.Remove(tmp)
		return err
	}
	// Preserve the source mtime. flattenSidecar stages nested files in a temp
	// tree first; without this the merge's "parent wins if newer" check would
	// compare the staging time (now) and overwrite the parent's newer position.
	_ = os.Chtimes(dst, si.ModTime(), si.ModTime())
	return nil
}

func hasSidecarData(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			// An unreadable nested sidecar is not proof of being empty.
			found = true
			return filepath.SkipDir
		}
		if !entry.IsDir() {
			found = true
		}
		return nil
	})
	return found
}

func hasSidecarContent(dir, stem string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		// An unreadable directory is not proof that the sidecar is orphaned.
		return true
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// An in-flight Amazon download still owns its .sdr. Treat a partial
		// with the same stem as live content instead of an orphan.
		for _, suffix := range []string{".tmp_content.partial", ".partial", ".part"} {
			if len(name) > len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) {
				if strings.EqualFold(name[:len(name)-len(suffix)], stem) {
					return true
				}
			}
		}
		ext := filepath.Ext(name)
		if strings.EqualFold(ext, ".sdr") {
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(name, ext), stem) {
			return true
		}
	}
	return false
}

// Package service holds the UI-independent InkBridge workflows used by the
// desktop GUI. It owns the Kindle mount, state files, WeRead session and
// catalog so GUI components do not reimplement the same policy.
package service

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/cache"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/library"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
	"github.com/robinhoo1973/go-epub"
	"github.com/robinhoo1973/go-kindle"
	"github.com/robinhoo1973/go-kindle/clippings"
	"github.com/robinhoo1973/go-state"
	"github.com/robinhoo1973/go-weread-epub"
)

// NoKindleRoot is the placeholder used while no Kindle is mounted.
const NoKindleRoot = "__no_kindle__"

// Options control how the app opens.
type Options struct {
	Root      string
	StateDir  string
	Settings  string
	KeepMount bool
	Mount     bool
	// LocalOnly skips session creation/authentication at startup. It keeps
	// local catalog, USB, conversion and notes work usable without touching
	// WeRead credentials or network.
	LocalOnly bool
}

// App is one InkBridge runtime: state, session and optional Kindle root.
type App struct {
	Root        string
	Paths       config.Paths
	State       map[string]any
	Ledger      map[string]any
	Settings    string
	Session     *weread.Session
	Config      library.Config
	MountedHere bool

	mu               sync.Mutex
	sessionAttempted bool
	stateMu          sync.Mutex
	sendMu           sync.Mutex
	keep             bool
	localOnly        bool

	noteMu        sync.Mutex
	noteConflicts map[string]map[string]NoteConflict

	cloudMu       sync.Mutex
	cloudAuth     *cloudAuthSession
	cloudOverride CloudSender

	// deliveryFileMu serializes catalog normalization with delete file work.
	deliveryFileMu sync.Mutex
	cacheOpenMu    sync.Mutex
	cacheStore     *cache.Store
	cacheErr       error
	cacheRetryAt   time.Time
	cacheClosed    bool
}

// Open loads state and, when possible, mounts a connected Kindle. A missing
// Kindle is not fatal: the GUI starts with the pi/state cache and polls USB.
func Open(opts Options) (*App, error) {
	paths := config.Default()
	if opts.StateDir != "" {
		paths.StateDir = opts.StateDir
		paths.StageDir = filepath.Join(paths.StateDir, "azw3")
		paths.NotesDir = filepath.Join(paths.StateDir, "notes")
		paths.StateFile = filepath.Join(paths.StateDir, config.StateFileName)
		paths.Ledger = filepath.Join(paths.StateDir, config.LedgerFileName)
	}
	app := &App{Root: NoKindleRoot, Paths: paths, keep: opts.KeepMount, localOnly: opts.LocalOnly}
	app.Config = library.DefaultConfig(paths.StateDir)
	app.Config.StageDir = paths.StageDir
	if opts.Root != "" {
		info, err := os.Stat(opts.Root)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("根目录不存在: %s", opts.Root)
		}
		if err := kindle.EnsureWritable(opts.Root); err != nil {
			return nil, err
		}
		app.Root = opts.Root
	} else if opts.Mount {
		if root, mounted, err := kindle.EnsureMounted(); err == nil {
			app.Root, app.MountedHere = root, mounted
		}
	}
	app.Settings = opts.Settings
	if app.Settings == "" && app.Root != NoKindleRoot {
		app.Settings = filepath.Join(app.Root, "koreader", "settings", "weread.lua")
	}
	app.State = state.Load(paths.StateFile, map[string]any{"books": map[string]any{}})
	app.Ledger = state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}})
	app.preferSQLiteState()
	return app, nil
}

func (a *App) logoutMarker() string {
	return filepath.Join(a.Paths.StateDir, "logged-out")
}

func (a *App) reloadSessionLocked() {
	a.sessionAttempted = true
	if _, err := os.Stat(a.logoutMarker()); err == nil {
		a.Session = nil
		return
	}
	session, err := weread.NewSession(a.Settings)
	if err != nil {
		a.Session = nil
		return
	}
	// The system proxy can take a moment to become reachable after a VM or
	// network wake-up. Retry the cookie exchange before treating saved
	// credentials as logged out and forcing a new QR scan.
	for attempt := 0; attempt < 3; attempt++ {
		session.EnsureAuth()
		if session.Cookie("wr_skey") != "" {
			a.Session = session
			return
		}
		if attempt < 2 {
			time.Sleep(250 * time.Millisecond)
		}
	}
	a.Session = nil
}

// Adopt wraps callers that already resolved the Kindle root, state and
// session (used by tests and embedding front ends).
func Adopt(root string, paths config.Paths, st, ledger map[string]any, settings string, session *weread.Session) *App {
	if root == "" {
		root = NoKindleRoot
	}
	app := &App{
		Root: root, Paths: paths, State: st, Ledger: ledger,
		Settings: settings, Session: session, sessionAttempted: true,
	}
	app.Config = library.DefaultConfig(paths.StateDir)
	app.Config.StageDir = paths.StageDir
	// JSON snapshots can be older than the SQLite mirror; prefer the newer
	// copy before any Adopt caller writes the old snapshot back.
	app.preferSQLiteState()
	return app
}

func (a *App) session() *weread.Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.localOnly {
		return nil
	}
	if a.Session == nil && !a.sessionAttempted {
		a.reloadSessionLocked()
	}
	return a.Session
}

// HasSession reports whether a WeRead session is available.
func (a *App) HasSession() bool { return a.session() != nil }

// LocalOnly reports whether this runtime was opened without WeRead auth.
func (a *App) LocalOnly() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.localOnly
}

// AccountVID exposes the current WeRead account scope for the GUI cache
// switch detection.
func (a *App) AccountVID() string { return a.accountVID() }

// ReloadSession picks up fresh native WeRead credentials.
func (a *App) ReloadSession() {
	_ = os.Remove(a.logoutMarker())
	a.mu.Lock()
	defer a.mu.Unlock()
	// An explicit login/reload exits startup-only local mode; otherwise the
	// session accessor would keep returning nil after a successful QR scan.
	a.localOnly = false
	a.reloadSessionLocked()
}

// Logout clears the in-memory session and persists a logout marker so the
// next launch does not auto-login from an older credential file.
func (a *App) Logout() error {
	a.mu.Lock()
	a.Session = nil
	a.sessionAttempted = true
	a.mu.Unlock()
	weread.ClearCredentials()
	if err := os.MkdirAll(a.Paths.StateDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(a.logoutMarker(), []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
}

// Profile returns the current WeRead web profile.
func (a *App) Profile(ctx context.Context) (*weread.UserProfile, error) {
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书未登录")
	}
	ch := make(chan struct {
		p   *weread.UserProfile
		err error
	}, 1)
	go func() {
		p, err := session.Profile()
		ch <- struct {
			p   *weread.UserProfile
			err error
		}{p, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.p, r.err
	}
}

// Avatar downloads and caches the current user's avatar. Third-party avatar
// hosts never receive the WeRead cookie jar.
func (a *App) Avatar(ctx context.Context, rawURL string) ([]byte, error) {
	session := a.session()
	if session == nil || rawURL == "" {
		return nil, fmt.Errorf("无头像")
	}
	sum := sha1.Sum([]byte(rawURL))
	cache := filepath.Join(a.Paths.StateDir, "avatars", hex.EncodeToString(sum[:8])+".img")
	if data, err := os.ReadFile(cache); err == nil && len(data) > 0 {
		return data, nil
	}
	ch := make(chan struct {
		data []byte
		err  error
	}, 1)
	go func() {
		data, err := session.Asset(rawURL, weread.Origin+"/")
		ch <- struct {
			data []byte
			err  error
		}{data, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		if !strings.HasPrefix(http.DetectContentType(r.data), "image/") {
			return nil, fmt.Errorf("头像不是图片")
		}
		writeImageCache(cache, r.data)
		return r.data, nil
	}
}

// writeImageCache atomically replaces a decoded avatar/cover cache file.
// Failures are deliberately ignored: the caller still has the bytes in memory.
func writeImageCache(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".part-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Rename(tmp, path)
	}
	if writeErr != nil {
		_ = os.Remove(tmp)
	}
}

// SetRoot switches the active Kindle root, or the no-Kindle placeholder.
func (a *App) SetRoot(root string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if root == "" {
		root = NoKindleRoot
	}
	a.Root = root
	if a.Settings == "" && root != NoKindleRoot {
		a.Settings = filepath.Join(root, "koreader", "settings", "weread.lua")
	}
	if !a.localOnly {
		a.reloadSessionLocked()
	}
}

// AttachKindle switches to a newly connected Kindle and reloads the plugin
// session settings from that volume.
func (a *App) AttachKindle(root string, mountedHere bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Root = root
	a.MountedHere = mountedHere
	if root != "" {
		a.Settings = filepath.Join(root, "koreader", "settings", "weread.lua")
	}
	if !a.localOnly {
		a.reloadSessionLocked()
	}
}

// RootPath returns the real Kindle root or "" when no Kindle is mounted.
func (a *App) RootPath() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Root == NoKindleRoot {
		return ""
	}
	return a.Root
}

// SaveState persists the JSON state/ledger in the same formats.
func (a *App) SaveState() error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return a.saveStateLocked()
}

func (a *App) saveStateLocked() error {
	if err := state.Save(a.Paths.StateFile, a.State); err != nil {
		return err
	}
	if err := state.Save(a.Paths.Ledger, a.Ledger); err != nil {
		return err
	}
	a.mirrorStateCache()
	return nil
}

// cloneMap deep-copies the JSON-shaped state maps. Catalog and long-running
// network work use snapshots so workers can keep mutating the live maps.
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneValue(item)
		}
		return out
	default:
		return v
	}
}

func (a *App) stateSnapshot() (map[string]any, map[string]any) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return cloneMap(a.State), cloneMap(a.Ledger)
}

// mergeBookState publishes a converted book's RecordState entry and persists.
func (a *App) mergeBookState(bookID string, snapshot map[string]any) {
	if bookID == "" || snapshot == nil {
		return
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	live, _ := a.State["books"].(map[string]any)
	source, _ := snapshot["books"].(map[string]any)
	if live == nil || source == nil {
		return
	}
	if entry, ok := source[bookID]; ok {
		live[bookID] = entry
	}
	_ = a.saveStateLocked()
}

// convertAndCopy runs a conversion against a state snapshot, then merges its
// book entry under the state lock. Holding the lock for the whole conversion
// would block catalog snapshots for minutes.
func (a *App) convertAndCopy(ctx context.Context, b *model.Book, root string) error {
	stateCopy, _ := a.stateSnapshot()
	if err := convert.ConvertAndCopy(ctx, b, root, stateCopy); err != nil {
		return err
	}
	a.mergeBookState(b.BookID, stateCopy)
	return a.MarkUSBDelivered(b)
}

// Catalog merges the local cache with the WeRead shelf.
func (a *App) Catalog(withRemote bool) ([]*model.Book, error) {
	var session *weread.Session
	if withRemote {
		session = a.session()
	}
	a.mu.Lock()
	root, cfg := a.Root, a.Config
	a.mu.Unlock()
	stateCopy, ledgerCopy := a.stateSnapshot()
	books, remote, _, err := library.RefreshLibrary(root, stateCopy, ledgerCopy, session, cfg, withRemote && session != nil)
	catalog := library.BuildCatalog(root, books, remote, cfg)
	localProgress := a.localProgressCacheSnapshot()
	for _, b := range catalog {
		b.LocalReadingProgress = -1
		if record, ok := localProgress[b.BookID]; ok && record.Percent >= 0 && record.Percent <= 100 {
			// Only a cache entry whose signature still matches is usable.
			// A stale entry becomes -1 so the GUI's background refresh
			// recomputes it; Catalog itself never parses the AZW3.
			if shelfSize, shelfMtime, sdrMtime, sigErr := localProgressSignature(b); sigErr == nil &&
				record.fresh(shelfSize, shelfMtime, sdrMtime) {
				b.LocalReadingProgress = record.Percent
				b.LocalReadingUpdated = record.At
			}
		}
		var mineNotes, publicNotes []model.Annotation
		notesKnown := true
		if cached, loadErr := a.loadNotesCache(b.BookID, noteKindMine); loadErr == nil {
			mineNotes = cached
			b.WereadNotes = len(cached)
		} else {
			notesKnown = false
		}
		if public, loadErr := a.loadNotesCache(b.BookID, noteKindPublic); loadErr == nil {
			publicNotes = public
			b.PublicNotes = len(public)
			b.HotNotes, b.FriendNotes = model.PublicNoteCounts(public)
		} else {
			notesKnown = false
		}
		// Catalog reads the authoritative SQLite/JSON note caches; overwrite
		// any stale library-scan flag rather than treating a corrupt mirror as
		// authoritative.
		b.NoteCountsUnknown = !notesKnown
		b.PublicCached = annotations.PublicCached(a.Paths.StateDir, b.BookID)
		// A Kindle/staged AZW3 counts as a built artifact even when its source
		// cache directory is gone: the file can still carry an older inline
		// notes appendix, so it must be allowed to become out of sync.
		localArtifact := b.Shelf != ""
		if !localArtifact && b.Staged != "" {
			if info, err := os.Stat(b.Staged); err == nil && !info.IsDir() && info.Size() > 0 {
				localArtifact = true
			}
		}
		if b.CacheDir == "" && !localArtifact {
			// Nothing has been built for this book yet, so cached note counts
			// are not a rebuild signal. Treat them as the baseline to avoid
			// bogus red dots / queue entries after --public-notes fills caches.
			b.LocalNotes, b.LocalPublicNotes = b.WereadNotes, b.PublicNotes
		}
		countsMismatch := b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
		// Counts alone cannot see an edited thought. Compare the metadata hash
		// against the account-scoped note caches; this is the same freshness
		// rule used by explicit builds, and it must drive the badge/queue too.
		hashMismatch := false
		if notesKnown && !countsMismatch && b.CacheDir != "" {
			meta := state.Load(filepath.Join(b.CacheDir, "metadata.json"), map[string]any{})
			stored, _ := meta["note_hash"].(string)
			if stored == "" || stored != noteDigest(mineNotes, publicNotes) {
				hashMismatch = true
			}
		}
		b.NotesOutOfSync = notesKnown && (countsMismatch || hashMismatch)
		if b.NotesOutOfSync && (b.CacheDir != "" || localArtifact) {
			// Inline notes require rebuilding the annotated main book.
			b.Stale = true
			if b.Status == "" || b.Status == "已入书架" || b.Status == "已转换待复制" {
				b.Status = "有更新"
			}
		}
	}
	// Serialize ledger attachment with DeleteKindle/NormalizeCloudCopies: a
	// scan that loaded rows just before a delete must not upsert a pre-delete
	// merged/sent row over the delete's tombstone.
	a.deliveryFileMu.Lock()
	a.attachDeliveries(catalog)
	a.deliveryFileMu.Unlock()
	return catalog, err
}

// Refresh clippings and notes for an already loaded catalog.
func (a *App) RefreshNotes(books []*model.Book) {
	clips, _ := clippings.ReadFile(a.Paths.ClipFile(a.Root))
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	library.AttachNotes(books, clips, a.Ledger)
}

// downloadNotes pulls the cloud notes for b into the same download directory
// as the book. It is best-effort: a notes failure must not discard a usable
// book download.
func (a *App) downloadNotes(ctx context.Context, b *model.Book, targetDir string) {
	session := a.session()
	if session == nil || b.BookID == "" {
		return
	}
	if err := ctx.Err(); err != nil {
		return
	}
	anns, err := annotations.Pull(session, b.BookID)
	if err != nil {
		return
	}
	// Match PullNotes: a note the user deleted locally must not be pulled back
	// in by the rebuild that a Download/ForceUpdate performs. A tombstone read
	// failure must not silently disable the filter.
	records, err := a.noteTombstoneRecords(b.BookID)
	if err != nil {
		return
	}
	anns, err = a.reconcileTombstoned(ctx, b, anns, records, false)
	if err != nil {
		return
	}
	if err := a.saveNotesCache(b.BookID, noteKindMine, anns); err != nil {
		return
	}
	_, _ = annotations.Export(a.Paths.NotesDir, b, anns)
	b.WereadNotes = len(anns)
	// Fetch the public shelf content once at download time. This keeps the
	// "笔记同步" plan limited to books that actually differ instead of every
	// downloaded book missing a pull marker.
	_, _ = a.PullPublicNotes(ctx, b)
	if len(anns) == 0 {
		return
	}
}

// noteSnapshot loads both note sets once. Note freshness checks used to call
// noteCounts and noteHash back to back, reading and unmarshalling the same
// rows four times per book.
func (a *App) loadNoteCaches(bookID string) ([]model.Annotation, []model.Annotation, error) {
	mine, err := a.loadNotesCache(bookID, noteKindMine)
	if err != nil {
		return nil, nil, fmt.Errorf("读取我的笔记缓存失败: %w", err)
	}
	public, err := a.loadNotesCache(bookID, noteKindPublic)
	if err != nil {
		return nil, nil, fmt.Errorf("读取书友缓存失败: %w", err)
	}
	return mine, public, nil
}

func (a *App) noteSnapshot(bookID string) ([]model.Annotation, []model.Annotation) {
	mine, err := a.loadNotesCache(bookID, noteKindMine)
	if err != nil {
		mine = nil
	}
	public, err := a.loadNotesCache(bookID, noteKindPublic)
	if err != nil {
		public = nil
	}
	return mine, public
}

// noteDigest fingerprints the full note contents, not just counts. Editing an
// existing thought does not change the count, but it must rebuild the EPUB.
func noteDigest(mine, public []model.Annotation) string {
	// nil and empty slices mean the same thing to users. Normalize before
	// JSON so SQLite (nil) and legacy JSON ([]) cannot produce different
	// note_hash values for the same zero-note book.
	if mine == nil {
		mine = []model.Annotation{}
	}
	if public == nil {
		public = []model.Annotation{}
	}
	data, _ := json.Marshal(struct {
		Mine   []model.Annotation
		Public []model.Annotation
	}{mine, public})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// noteHash returns the fresh-content digest for one book.
func (a *App) noteHash(bookID string) string {
	mine, public := a.noteSnapshot(bookID)
	return noteDigest(mine, public)
}

// noteCounts returns the current my/public note cache sizes.
func (a *App) noteCounts(bookID string) (int, int) {
	mine, public := a.noteSnapshot(bookID)
	return len(mine), len(public)
}

// localPublicSplit returns the split stored into build metadata. A failed
// public-cache read is unknown, not zero.
func (a *App) localPublicSplit(bookID string) (hot, friend int) {
	anns, err := a.loadNotesCache(bookID, noteKindPublic)
	if err != nil {
		return -1, -1
	}
	return model.PublicNoteCounts(anns)
}

// writeNoteCounts records the note counts used to build the current files.
// Pulling notes does not touch this baseline; only rebuilding does.
func (a *App) writeNoteCounts(dir string, b *model.Book) {
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if meta == nil {
		meta = map[string]any{}
	}
	mineAnns, mineErr := a.loadNotesCache(b.BookID, noteKindMine)
	if mineErr != nil {
		b.NoteCountsUnknown = true
		return
	}
	publicAnns, publicErr := a.loadNotesCache(b.BookID, noteKindPublic)
	if publicErr != nil {
		b.NoteCountsUnknown = true
		return
	}
	mine, public := len(mineAnns), len(publicAnns)
	hot, friend := model.PublicNoteCounts(publicAnns)
	meta["book_id"] = b.BookID
	meta["title"] = b.Title
	meta["author"] = b.Author
	// Preserve a cover-less build's stale marker; only a build that carried
	// its cover may claim to be the current generator version.
	if fmt.Sprint(meta["cover_embedded"]) != "false" {
		meta["generator_version"] = epub.GeneratorVersion
	}
	meta["my_notes"] = mine
	meta["public_notes"] = public
	meta["hot_notes"] = hot
	meta["friend_notes"] = friend
	// The artifact was built from an earlier cache snapshot than this read:
	// notes can be deleted while the AZW3 conversion runs. Keep the hash the
	// build actually embedded so the next Catalog scan still flags the file as
	// stale instead of blessing an artifact that lacks the deleted note.
	if existing, _ := meta["note_hash"].(string); existing == "" {
		meta["note_hash"] = noteDigest(mineAnns, publicAnns)
	}
	if err := state.Save(filepath.Join(dir, "metadata.json"), meta); err != nil {
		// Keep the catalog honest: a failed baseline write must not look like a
		// successful zero-count rebuild.
		b.NoteCountsUnknown = true
	}
}

// stagedReady reports whether a staged AZW3 is a real, non-empty file. An
// interrupted conversion can leave a zero-byte file that os.Stat alone would
// happily accept and later copy to the Kindle.
func stagedReady(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// generatedByCurrent reports whether the download directory was produced by
// the current EPUB generator. Missing metadata is treated as stale so the
// footnote fixes cannot be hidden behind an old cache.
func generatedByCurrent(dir string) bool {
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	return fmt.Sprint(meta["generator_version"]) == fmt.Sprint(epub.GeneratorVersion)
}

// noteCountsCurrent reports whether the generated files were built with the
// same note counts as the current caches.
func (a *App) noteCountsCurrent(dir string, b *model.Book) bool {
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	mine, public, err := a.loadNoteCaches(b.BookID)
	if err != nil {
		b.NoteCountsUnknown = true
		return false
	}
	return fmt.Sprint(meta["my_notes"]) == fmt.Sprint(len(mine)) &&
		fmt.Sprint(meta["public_notes"]) == fmt.Sprint(len(public)) &&
		fmt.Sprint(meta["note_hash"]) == noteDigest(mine, public)
}

// Download builds the EPUB for b into the Kindle cache when mounted, or the
// pi/state cache otherwise.
func (a *App) Download(ctx context.Context, b *model.Book, progress func(done, total int, label string)) (*model.Book, error) {
	return a.download(ctx, b, progress, false, false)
}

// supportedSourceFormat rejects non-text WeRead entries before any chapter
// fetch. An empty Format is legacy/cached data and stays accepted.
func supportedSourceFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "epub", "txt", "azw3":
		// azw3 is the local cached artifact format, not a WeRead source
		// format; rebuilds of downloaded books must stay allowed.
		return true
	default:
		return false
	}
}

// download is Download with an optional cache bypass used by the red-dot
// forced update. skipNotes is set when the caller already pulled the private
// and public caches, so a fresh base build must not fetch them a second time.
func (a *App) download(ctx context.Context, b *model.Book, progress func(done, total int, label string), force, skipNotes bool) (*model.Book, error) {
	if b == nil {
		return b, fmt.Errorf("没有选中书籍")
	}
	if !supportedSourceFormat(b.Format) {
		return b, fmt.Errorf("暂不支持 %s 格式；当前只支持 EPUB/TXT", b.Format)
	}
	// The standalone notes book is no longer produced; remove leftovers whenever the
	// main book is rebuilt so users stop seeing two AZW3 files for one book.
	defer a.removeStandaloneNotes(b)
	targetDir := filepath.Join(a.Paths.StateDir, "epub", b.BookID)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return b, err
	}
	out := filepath.Join(targetDir, convert.FatName(b.Title)+" - full.epub")
	base := filepath.Join(targetDir, "base.epub")

	// Reuse a current annotated EPUB only when its note baseline still
	// matches the caches. Otherwise rebuild from the cached base EPUB.
	if !force && generatedByCurrent(targetDir) && a.noteCountsCurrent(targetDir, b) {
		if info, err := os.Stat(out); err == nil && info.Size() > 0 {
			b.EPUBPath, b.CacheDir, b.Status = out, targetDir, "待转换"
			return b, nil
		}
	}
	if !force && generatedByCurrent(targetDir) {
		if info, err := os.Stat(base); err == nil && info.Size() > 0 {
			// Note sync already pulled the caches; do not hit the network
			// again just to rebuild the annotated package.
			anns, pubs, err := a.loadNoteCaches(b.BookID)
			if err != nil {
				return b, fmt.Errorf("读取笔记缓存失败，保留现有文件: %w", err)
			}
			mine, public := len(anns), len(pubs)
			if err := epub.AddNotesAppendix(base, out, b.BookID, b.Title, b.Author, toEpubNotes(anns), toEpubNotes(pubs)); err != nil {
				return b, err
			}
			// The annotated EPUB was just rebuilt, so the existing staged
			// AZW3 no longer matches it. Mark the book stale or
			// ConvertAndCopy/PrepareKindle may reuse the old staged file
			// instead of converting the fresh EPUB.
			coverEmbedded := true
			if meta := state.Load(filepath.Join(targetDir, "metadata.json"), map[string]any{}); meta != nil {
				coverEmbedded = fmt.Sprint(meta["cover_embedded"]) != "false"
			}
			b.EPUBPath, b.CacheDir, b.Status, b.Stale = out, targetDir, "待转换", true
			return b, a.saveBookMetadata(targetDir, b, base, mine, public, coverEmbedded, noteDigest(anns, pubs))
		}
	}
	if !force && b.EPUBPath != "" && b.EPUBPath != out && generatedByCurrent(filepath.Dir(b.EPUBPath)) && a.noteCountsCurrent(filepath.Dir(b.EPUBPath), b) {
		if info, err := os.Stat(b.EPUBPath); err == nil && !info.IsDir() {
			if err := copyAtomic(b.EPUBPath, out); err != nil {
				return b, err
			}
			if meta, err := os.ReadFile(filepath.Join(filepath.Dir(b.EPUBPath), "metadata.json")); err == nil {
				_ = os.WriteFile(filepath.Join(targetDir, "metadata.json"), meta, 0o644)
			}
			b.EPUBPath, b.CacheDir, b.Status = out, targetDir, "待转换"
			return b, nil
		}
	}
	// Download the base book once. The annotated EPUB is generated from it
	// on every note sync, so chapters never need to be fetched again.
	session := a.session()
	if session == nil {
		return b, fmt.Errorf("微信读书登录态不可用，且没有可复用的基础 EPUB，请先扫码登录")
	}
	coverEmbedded := b.CoverURL == ""
	if err := epubbuild.BuildFromWeRead(session, b.BookID, b.Title, b.Author, base, epubbuild.Options{
		Context:  ctx,
		CoverURL: b.CoverURL,
		Progress: progress,
		Logf:     func(string, ...any) {},
		OnCover: func(ok bool) {
			// An empty CoverURL means there is no cover to fetch; OnCover(false)
			// must not make a cover-less book permanently stale.
			if strings.TrimSpace(b.CoverURL) != "" {
				coverEmbedded = ok
			}
		},
	}); err != nil {
		return b, err
	}
	if !skipNotes {
		a.downloadNotes(ctx, b, targetDir)
	}
	anns, pubs, err := a.loadNoteCaches(b.BookID)
	if err != nil {
		return b, fmt.Errorf("读取笔记缓存失败: %w", err)
	}
	mine, public := len(anns), len(pubs)
	if err := epub.AddNotesAppendix(base, out, b.BookID, b.Title, b.Author, toEpubNotes(anns), toEpubNotes(pubs)); err != nil {
		return b, err
	}
	b.EPUBPath, b.CacheDir, b.Status, b.Stale = out, targetDir, "待转换", true
	return b, a.saveBookMetadata(targetDir, b, base, mine, public, coverEmbedded, noteDigest(anns, pubs))
}

func (a *App) saveBookMetadata(dir string, b *model.Book, base string, mine, public int, coverEmbedded bool, noteHash string) error {
	hot, friend := a.localPublicSplit(b.BookID)
	meta := map[string]any{
		"book_id": b.BookID, "title": b.Title, "author": b.Author,
		"format": "epub", "cached_full_book": b.EPUBPath, "cached_file": b.EPUBPath,
		"base_epub": base, "cached_chapters": map[string]any{}, "source": "weread-network",
		"cover": b.CoverURL, "coverUrl": b.CoverURL,
		"cover_embedded": coverEmbedded,
		"my_notes":       mine,
		"public_notes":   public,
		"hot_notes":      hot,
		"friend_notes":   friend,
		// Digest of the exact slices embedded by AddNotesAppendix. Reading
		// the cache again here would let a concurrent note deletion bless an
		// artifact that still contains the deleted note.
		"note_hash":     noteHash,
		"downloaded_at": time.Now().Unix(),
	}
	// A build without its cover is not current: keeping generator_version out
	// makes the next catalog scan mark it stale so the cover is retried.
	if coverEmbedded {
		meta["generator_version"] = epub.GeneratorVersion
	}
	return state.Save(filepath.Join(dir, "metadata.json"), meta)
}

// removeIntermediateEPUB deletes the EPUB after AZW3 conversion while keeping
// a chapter index for later Kindle-note matching.
func (a *App) removeIntermediateEPUB(b *model.Book) {
	if b.EPUBPath == "" {
		return
	}
	idx, err := epub.Load(b.EPUBPath)
	if err != nil || idx == nil {
		return
	}
	dir := filepath.Dir(b.EPUBPath)
	if err := epub.SaveIndex(filepath.Join(dir, "epub-index.json"), idx); err != nil {
		return
	}
	if err := os.Remove(b.EPUBPath); err != nil {
		return
	}
	b.EPUBPath = ""
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if meta == nil {
		meta = map[string]any{}
	}
	meta["cached_full_book"] = ""
	meta["cached_file"] = ""
	meta["epub_deleted_at"] = time.Now().Unix()
	_ = state.Save(filepath.Join(dir, "metadata.json"), meta)
}

// ForceUpdate is the red-dot action: pull the latest notes, bypass the EPUB
// and AZW3 caches, and rebuild the single main book with its inline appendix.
func (a *App) ForceUpdate(ctx context.Context, b *model.Book, progress func(done, total int, label string)) error {
	if !a.HasSession() {
		return fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	// Use the same private-note path as SyncBook so tombstone filtering,
	// cache persistence and exports behave identically on a forced rebuild.
	// A notes-endpoint/export outage must not block the file rebuild this
	// path exists for: keep failing closed only for a canceled run or an
	// unavailable tombstone ledger.
	if _, err := a.PullNotes(ctx, b); err != nil && (ctx.Err() != nil || errors.Is(err, errLedgerUnavailable)) {
		return err
	}
	// Public content is best-effort; the main book rebuild must still run if
	// one community endpoint is unavailable.
	_, _ = a.PullPublicNotes(ctx, b)
	// Notes were pulled above; a forced base rebuild must not pull them again.
	if _, err := a.download(ctx, b, progress, true, true); err != nil {
		return err
	}
	b.Stale = true
	if root := a.RootPath(); root != "" {
		if err := a.USBEligibleForWrite(b); err != nil {
			return err
		}
		if err := a.convertAndCopy(ctx, b, root); err != nil {
			return err
		}
	} else if err := convert.ConvertBook(ctx, b); err != nil {
		return err
	}
	dir := filepath.Dir(b.EPUBPath)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	return a.SaveState()
}

// Convert converts the cached EPUB and copies it to the Kindle shelf.
func (a *App) Convert(ctx context.Context, b *model.Book, progress func(done, total int, label string)) error {
	a.mu.Lock()
	root := a.Root
	a.mu.Unlock()
	if root == "" || root == NoKindleRoot {
		return fmt.Errorf("未检测到 Kindle")
	}
	if err := a.USBEligibleForWrite(b); err != nil {
		return err
	}
	if b.EPUBPath == "" {
		if stagedReady(b.Staged) && !b.Stale {
			if err := convert.CopyBookToShelf(b, root); err != nil {
				return err
			}
			if err := a.MarkUSBDelivered(b); err != nil {
				return err
			}
			a.removeStandaloneNotes(b)
			return a.SaveState()
		}
		return fmt.Errorf("EPUB 已删除，需要重新同步更新: %s", b.Title)
	}
	if !generatedByCurrent(filepath.Dir(b.EPUBPath)) || !a.noteCountsCurrent(filepath.Dir(b.EPUBPath), b) {
		if _, err := a.Download(ctx, b, progress); err != nil {
			return err
		}
		b.Stale = true
	}
	if err := a.convertAndCopy(ctx, b, root); err != nil {
		return err
	}
	dir := filepath.Dir(b.EPUBPath)
	// Do not pull notes here. The main AZW3 now embeds the note cache, so a
	// pull after ConvertAndCopy would leave the converted book behind while
	// writeNoteCounts below records the newer cache as the build baseline,
	// hiding the difference from Catalog. Note syncing belongs to SyncBook,
	// which pulls before rebuilding.
	a.removeStandaloneNotes(b)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	return a.SaveState()
}

// PrepareKindle downloads and converts when no Kindle is attached, leaving an
// AZW3 in the staging directory.
func (a *App) PrepareKindle(ctx context.Context, b *model.Book) error {
	// The staged path is a convention, not proof a file exists. Publish the
	// local flag only after the conversion/copy actually produced a file.
	defer func() {
		if stagedReady(b.Staged) {
			b.LocalAZW3 = true
		}
	}()
	if b.EPUBPath == "" {
		if stagedReady(b.Staged) && !b.Stale {
			return nil
		}
		if _, err := a.Download(ctx, b, nil); err != nil {
			return err
		}
	} else if !generatedByCurrent(filepath.Dir(b.EPUBPath)) || !a.noteCountsCurrent(filepath.Dir(b.EPUBPath), b) {
		// Download can rebuild from the cached base EPUB without a session;
		// it returns the login error only when the network is unavoidable.
		if _, err := a.Download(ctx, b, nil); err != nil {
			return err
		}
		b.Stale = true
	}
	// Do not pull notes here: the main AZW3 embeds the note cache, and a pull
	// after the build would advance the metadata baseline below without the
	// converted book containing those notes.
	dir := filepath.Dir(b.EPUBPath)
	if stagedReady(b.Staged) && !b.Stale {
		a.removeStandaloneNotes(b)
		a.removeIntermediateEPUB(b)
		a.writeNoteCounts(dir, b)
		return nil
	}
	if err := convert.ConvertBook(ctx, b); err != nil {
		return err
	}
	a.removeStandaloneNotes(b)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	return nil
}

// DeleteKindleCache removes the EPUB and Kindle sidecar for b.
func (a *App) DeleteCachedBook(b *model.Book) error {
	if b.EPUBPath != "" {
		_ = os.Remove(b.EPUBPath)
		sidecar := strings.TrimSuffix(b.EPUBPath, filepath.Ext(b.EPUBPath)) + ".sdr"
		_ = os.RemoveAll(sidecar)
	}
	a.removeStandaloneNotes(b)
	b.EPUBPath = ""
	b.OnUSBCache = false
	b.Status = "待转换"
	return nil
}

// removeStandaloneNotes deletes every artifact of the previous companion
// "读书笔记" book: staged AZW3, generated EPUB/notes EPUB, and the device copy
// with its .sdr. Notes now live only in the main book's read-only appendix.
func (a *App) removeStandaloneNotes(b *model.Book) {
	if b == nil {
		return
	}
	if b.BookID != "" {
		_ = os.Remove(filepath.Join(a.Paths.StageDir, b.BookID+"-notes.azw3"))
		_ = os.RemoveAll(filepath.Join(a.Paths.StageDir, b.BookID+"-notes.azw3.sdr"))
		_ = os.Remove(filepath.Join(a.Paths.NotesDir, b.BookID, "weread-notes.epub"))
	}
	if b.EPUBPath != "" {
		_ = os.Remove(filepath.Join(filepath.Dir(b.EPUBPath), convert.FatName(b.Title)+" - 读书笔记.epub"))
	}
	if b.CacheDir != "" {
		_ = os.Remove(filepath.Join(b.CacheDir, convert.FatName(b.Title)+" - 读书笔记.epub"))
	}
	if b.Shelf != "" {
		dir := filepath.Dir(b.Shelf)
		notesAZW3 := filepath.Join(dir, convert.FatName(b.Title+" - 读书笔记")+".azw3")
		_ = os.Remove(notesAZW3)
		_ = os.RemoveAll(strings.TrimSuffix(notesAZW3, filepath.Ext(notesAZW3)) + ".sdr")
		_ = os.RemoveAll(notesAZW3 + ".sdr")
	}
}

// removeWithWindowsRetry retries deletes briefly while the Kindle indexer or
// antivirus holds a file on Windows. Other platforms get one attempt.
func removeWithWindowsRetry(path string, all bool) error {
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		if all {
			err = os.RemoveAll(path)
		} else {
			err = os.Remove(path)
		}
		if err == nil || os.IsNotExist(err) || runtime.GOOS != "windows" {
			return err
		}
		var errno syscall.Errno
		if !errors.As(err, &errno) || (errno != 32 && errno != 33) {
			return err
		}
		time.Sleep(time.Duration(50*(attempt+1)) * time.Millisecond)
	}
	return err
}

// DeleteKindle removes the shelf AZW3, its .sdr directory, and the local
// offline copies (including any older companion notes book). Removing the
// staged file too is what makes the card's AZW3 indicator go gray immediately
// instead of still reporting an offline copy that the user asked to delete.
func (a *App) DeleteKindle(b *model.Book) error {
	a.deliveryFileMu.Lock()
	defer a.deliveryFileMu.Unlock()
	// Remove the local offline copy first. It is the most likely removal to
	// fail (Windows locks/AV), and failing after the device AZW3 and .sdr are
	// already gone would report a total failure while the reading position
	// had been irreversibly destroyed.
	staged := b.Staged
	if staged == "" && b.BookID != "" {
		// Not every catalog path fills Staged (eg. an adopted remote entry);
		// the staging convention is still <stage>/<bookID>.azw3.
		staged = filepath.Join(a.Paths.StageDir, b.BookID+".azw3")
	}
	if staged != "" {
		if err := removeWithWindowsRetry(staged, false); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除本地 AZW3 失败: %w", err)
		}
	}
	if b.Shelf != "" {
		// The main AZW3 must really disappear before the catalog is told it
		// did: a locked/read-only mount used to report success and then the
		// next scan restored the green icon.
		if err := removeWithWindowsRetry(b.Shelf, false); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除 Kindle 文件失败: %w", err)
		}
		sidecar := sdrPath(b.Shelf)
		if err := removeWithWindowsRetry(sidecar, true); err != nil {
			// The book file is already gone. Keep the delete successful and
			// close the delivery row; a locked sidecar is a warning, not a
			// reason to leave USB/cloud gates blocked forever.
			fmt.Fprintf(os.Stderr, "删除阅读进度失败（继续关闭投送记录）：%v\n", err)
		}
	}
	a.removeStandaloneNotes(b)
	if err := a.markUSBDeleted(b); err != nil {
		return err
	}
	// Deleting the book must close the cloud row regardless of which
	// transport the catalog currently reports; otherwise a stale active row
	// keeps blocking both USB and cloud delivery. Remove the corresponding
	// Send-to-Kindle file(s) first so a later catalog scan cannot resurrect
	// the book from a leftover alias.
	cloudRow, hasCloud, cloudErr := a.deliveryAnyAccount(b.BookID, model.TransportCloud, "")
	if cloudErr != nil {
		if ledgerUnavailable(cloudErr) {
			// Files are already gone; do not turn a degraded ledger into a
			// failed delete. The stale cloud row can be closed on reconcile.
			hasCloud = false
		} else {
			return cloudErr
		}
	}
	sku := b.CloudSKU
	if hasCloud && cloudRow.SKU != "" {
		sku = cloudRow.SKU
	}
	var cleanup []string
	cleanup = append(cleanup, b.AliasPaths...)
	if b.CloudPath != "" {
		cleanup = append(cleanup, b.CloudPath)
	}
	if sku != "" {
		if path := findSKUFile(a.RootPath(), sku); path != "" {
			cleanup = append(cleanup, path)
		}
	}
	seen := map[string]bool{}
	for _, path := range cleanup {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		info, statErr := os.Stat(path)
		if statErr != nil || info.IsDir() || !isSendToKindleCopy(path) {
			continue
		}
		owned := (hasCloud && sku != "" && strings.Contains(strings.ToUpper(filepath.Base(path)), strings.ToUpper(sku))) ||
			(b.CloudPath != "" && path == b.CloudPath)
		if !owned {
			continue
		}
		if err := removeWithWindowsRetry(path, false); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除云端副本失败: %w", err)
		}
		if err := removeWithWindowsRetry(sdrPath(path), true); err != nil {
			return fmt.Errorf("删除云端副本阅读进度失败: %w", err)
		}
	}
	if store := a.cacheDB(); store != nil {
		// The files are already gone; a ledger write failure is advisory (D2).
		_, _ = store.MarkDeliveryDeletedAnyAccount(b.BookID, model.TransportCloud)
	}
	b.CloudState = model.DeliveryDeleted
	b.CloudPath = ""
	b.Shelf = ""
	b.Staged = ""
	b.Transport = ""
	if b.EPUBPath != "" {
		b.Status = "待转换"
	} else {
		b.Status = "未下载"
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if books, ok := a.State["books"].(map[string]any); ok {
		if entry, ok := books[b.BookID].(map[string]any); ok {
			entry["shelf_size"] = nil
			entry["azw3_size"] = nil
		}
	}
	return a.saveStateLocked()
}

func copyAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// A fixed ".part" name let two downloads write into each other's temp.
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
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

type tombstoneMatch int

const (
	tombstoneSame tombstoneMatch = iota
	tombstoneEdited
	tombstoneRecreated
	tombstoneAmbiguous
)

// tombstoneVerdict compares the deleted cloud object with the current pull.
// A different remote ID is only treated as a re-created note when both server
// create times are known and the pulled note is newer; anything ambiguous is
// hidden locally but never cloud-deleted (deletion is irreversible).
func tombstoneVerdict(rec cache.TombstoneRecord, ann model.Annotation) tombstoneMatch {
	identity := noteIdentity(ann.Text, ann.Note)
	sameText := rec.TextKey == "" || identity == rec.TextKey
	if rec.RemoteID != "" && ann.RemoteID != "" {
		if rec.RemoteID == ann.RemoteID {
			if sameText {
				return tombstoneSame
			}
			return tombstoneEdited
		}
		if rec.CloudCreatedAt > 0 && ann.CreatedAt > rec.CloudCreatedAt {
			return tombstoneRecreated
		}
		return tombstoneAmbiguous
	}
	if rec.CloudCreatedAt > 0 && ann.CreatedAt > 0 {
		if ann.CreatedAt == rec.CloudCreatedAt {
			if sameText {
				return tombstoneSame
			}
			return tombstoneEdited
		}
	}
	// Legacy rows and missing identity metadata cannot prove the pulled row is
	// the object the user deleted. Hide it, keep the cloud copy, offer restore.
	return tombstoneAmbiguous
}

// reconcileTombstoned filters local deletions and, when deleteCloud is true,
// removes the matching WeRead rows. A cloud edit made after the local delete is
// kept visible and recorded as a conflict instead of being silently discarded.
func (a *App) reconcileTombstoned(ctx context.Context, b *model.Book, anns []model.Annotation, records []cache.TombstoneRecord, deleteCloud bool) ([]model.Annotation, error) {
	dead, deadText, cloudDead, cloudDeadText := tombstoneSets(records)
	byKey := make(map[string]cache.TombstoneRecord, len(records))
	for _, rec := range records {
		byKey[rec.Key] = rec
	}
	a.clearNoteConflicts(b.BookID)
	var revived []string
	for _, ann := range anns {
		rec, ok := byKey[ann.Key]
		identity := noteIdentity(ann.Text, ann.Note)
		if ok {
			switch tombstoneVerdict(rec, ann) {
			case tombstoneRecreated:
				// The user re-created the note at the same location with a new
				// cloud object. Retire the tombstone and show the new note.
				revived = append(revived, ann.Key)
				delete(dead, ann.Key)
				delete(cloudDead, ann.Key)
				delete(deadText, identity)
				delete(cloudDeadText, identity)
				continue
			case tombstoneEdited:
				a.addNoteConflict(NoteConflict{
					BookID: b.BookID, Key: ann.Key, Text: ann.Text,
					CloudNote: ann.Note, Annotation: ann,
				})
				delete(dead, ann.Key)
				delete(cloudDead, ann.Key)
				delete(deadText, identity)
				delete(cloudDeadText, identity)
				continue
			case tombstoneAmbiguous:
				// Hidden locally, never deleted in the cloud.
				delete(cloudDead, ann.Key)
				continue
			}
		}
		if !deleteCloud || !cloudDead[ann.Key] {
			continue
		}
		if err := omni.DeleteAnnotation(ctx, a.session(), b, ann); err != nil {
			return nil, fmt.Errorf("同步删除微信读书笔记失败: %w", err)
		}
	}
	if len(revived) > 0 {
		if store := a.cacheDB(); store != nil {
			if err := store.RemoveTombstones(a.accountVID(), b.BookID, revived); err != nil {
				return nil, err
			}
		}
	}
	return filterTombstonedText(filterTombstoned(anns, dead), deadText), nil
}

// PullNotes fetches the current WeRead highlights and thoughts into the local
// read-only cache and Markdown/JSON exports. It never edits the EPUB.
func (a *App) PullNotes(ctx context.Context, b *model.Book) ([]model.Annotation, error) {
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	anns, err := annotations.Pull(session, b.BookID)
	if err != nil {
		return nil, err
	}
	records, err := a.noteTombstoneRecords(b.BookID)
	if err != nil {
		// Fail closed: without the deleted-note set we would re-import notes
		// the user removed locally and embed them into the next build.
		return nil, fmt.Errorf("读取本地删除记录失败: %w", err)
	}
	anns, err = a.reconcileTombstoned(ctx, b, anns, records, true)
	if err != nil {
		return nil, err
	}
	if err := a.saveNotesCache(b.BookID, noteKindMine, anns); err != nil {
		return nil, err
	}
	if _, err := annotations.Export(a.Paths.NotesDir, b, anns); err != nil {
		return nil, err
	}
	b.WereadNotes = len(anns)
	return anns, nil
}

// PullPublicNotes fetches read-only public WeRead content: popular
// highlights, public thoughts under them, and public book reviews. It uses a
// separate cache and never marks the rows as mine.
func (a *App) PullPublicNotes(ctx context.Context, b *model.Book) ([]model.Annotation, error) {
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	anns, pullErr := annotations.PullPublic(session, b.BookID)
	var cacheErr error
	if pullErr == nil || len(anns) > 0 {
		cacheErr = a.saveNotesCache(b.BookID, noteKindPublic, anns)
		if cacheErr == nil {
			// Markdown/JSON export is convenience output, not the source of
			// truth. A full NotesDir must not turn a successful cache write
			// into a false "public notes failed" state.
			_, _ = annotations.ExportPublic(a.Paths.NotesDir, b, anns)
		}
	}
	// Only publish a new count when both the pull and the cache write
	// succeeded. A partial/error pull must not make the catalog believe the
	// old public-note baseline was replaced.
	if pullErr == nil && cacheErr == nil {
		b.PublicNotes = len(anns)
		b.HotNotes, b.FriendNotes = model.PublicNoteCounts(anns)
	}
	if cacheErr != nil {
		if pullErr != nil {
			return anns, fmt.Errorf("%v；保存书友笔记失败: %w", pullErr, cacheErr)
		}
		return anns, fmt.Errorf("保存书友笔记失败: %w", cacheErr)
	}
	return anns, pullErr
}

// CachedNotes reads the last pulled cloud notes without touching the network.
func (a *App) CachedNotes(b *model.Book) ([]model.Annotation, error) {
	return a.loadNotesCache(b.BookID, noteKindMine)
}

// CachedPublicNotes reads the separate read-only public-notes cache.
func (a *App) CachedPublicNotes(b *model.Book) ([]model.Annotation, error) {
	return a.loadNotesCache(b.BookID, noteKindPublic)
}

// ExportCachedNotes writes Markdown/JSON for an explicit note list.
func (a *App) ExportCachedNotes(b *model.Book, anns []model.Annotation) (string, error) {
	return annotations.Export(a.Paths.NotesDir, b, anns)
}

// Notes exports the new clippings for b and persists the ledger.
func (a *App) Notes(b *model.Book) (string, []notes.Record, error) {
	records := notes.Extract(b)
	out, err := notes.WriteFiles(a.Paths.NotesDir, b, records)
	if err != nil {
		return "", nil, err
	}
	return out, records, a.SaveState()
}

// NoteConflict is a cloud note that changed after the user deleted it
// locally. The user decides whether to keep the cloud edit or delete it.
type NoteConflict struct {
	BookID     string           `json:"book_id"`
	Key        string           `json:"key"`
	Text       string           `json:"text"`
	CloudNote  string           `json:"cloud_note"`
	Annotation model.Annotation `json:"-"`
}

func (a *App) addNoteConflict(c NoteConflict) {
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	if a.noteConflicts == nil {
		a.noteConflicts = map[string]map[string]NoteConflict{}
	}
	if a.noteConflicts[c.BookID] == nil {
		a.noteConflicts[c.BookID] = map[string]NoteConflict{}
	}
	a.noteConflicts[c.BookID][c.Key] = c
}

// NoteConflicts returns cloud edits that need a user decision.
func (a *App) NoteConflicts(bookID string) []NoteConflict {
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	byKey := a.noteConflicts[bookID]
	out := make([]NoteConflict, 0, len(byKey))
	for _, c := range byKey {
		out = append(out, c)
	}
	return out
}

func (a *App) clearNoteConflicts(bookID string) {
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	delete(a.noteConflicts, bookID)
}

func (a *App) dropNoteConflicts(bookID string, keys []string) []NoteConflict {
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	byKey := a.noteConflicts[bookID]
	out := make([]NoteConflict, 0, len(keys))
	for _, key := range keys {
		if c, ok := byKey[key]; ok {
			out = append(out, c)
			delete(byKey, key)
		}
	}
	return out
}

func (a *App) restoreNoteConflicts(conflicts []NoteConflict) {
	for _, c := range conflicts {
		a.addNoteConflict(c)
	}
}

// ResolveNoteConflict applies the user's choice for one changed cloud note.
func (a *App) ResolveNoteConflict(ctx context.Context, b *model.Book, key string, keepCloud bool) error {
	return a.ResolveNoteConflicts(ctx, b, []string{key}, keepCloud)
}

// ResolveNoteConflicts applies one choice to a batch of conflicts. Cache and
// tombstone writes are batched; cloud deletes remain one request per note.
func (a *App) ResolveNoteConflicts(ctx context.Context, b *model.Book, keys []string, keepCloud bool) error {
	conflicts := a.dropNoteConflicts(b.BookID, keys)
	if len(conflicts) == 0 {
		return nil
	}
	store := a.cacheDB()
	if store == nil {
		a.restoreNoteConflicts(conflicts)
		return fmt.Errorf("%w：本地删除记录不可用", errLedgerUnavailable)
	}
	if keepCloud {
		if err := store.RemoveTombstones(a.accountVID(), b.BookID, keys); err != nil {
			a.restoreNoteConflicts(conflicts)
			return err
		}
		return nil
	}
	session := a.session()
	if session == nil {
		a.restoreNoteConflicts(conflicts)
		return fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	for i, c := range conflicts {
		if err := omni.DeleteAnnotation(ctx, session, b, c.Annotation); err != nil {
			a.restoreNoteConflicts(conflicts[i:])
			return err
		}
	}
	textKeys := make([]string, len(conflicts))
	for i, c := range conflicts {
		textKeys[i] = noteIdentity(c.Annotation.Text, c.Annotation.Note)
	}
	if err := store.AddTombstoneEntries(a.accountVID(), b.BookID, keys, textKeys, "delete"); err != nil {
		a.restoreNoteConflicts(conflicts)
		return err
	}
	anns, err := a.loadNotesCache(b.BookID, noteKindMine)
	if err != nil {
		return err
	}
	remove := make(map[string]bool, len(keys))
	for _, key := range keys {
		remove[key] = true
	}
	if err := a.saveNotesCache(b.BookID, noteKindMine, filterTombstoned(anns, remove)); err != nil {
		return err
	}
	b.Stale = true
	return nil
}

// SyncBookResult summarizes one queued full sync.
type SyncBookResult struct {
	MyNotes, PublicNotes      int
	HotNotes, FriendNotes     int
	PublicErr                 string
	Rebuilt                   bool
	Uploaded, Skipped, Failed int
}

// SyncBook pulls both note sources, rebuilds stale files when needed, and
// uploads only local notes absent from the cloud. It is the worker behind the
// toolbar queue.
func (a *App) SyncBook(ctx context.Context, b *model.Book, progress func(done, total int, label string)) (SyncBookResult, error) {
	var res SyncBookResult
	if !a.HasSession() {
		return res, fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	anns, err := a.PullNotes(ctx, b)
	if err != nil {
		return res, err
	}
	res.MyNotes = len(anns)
	public, publicErr := a.PullPublicNotes(ctx, b)
	res.PublicNotes = len(public)
	res.HotNotes, res.FriendNotes = model.PublicNoteCounts(public)
	if publicErr != nil {
		res.PublicErr = publicErr.Error()
	}

	// Inline notes are part of the main AZW3, so a note change must rebuild
	// the annotated book. The cached base EPUB avoids fetching chapters again.
	cloudPendingConvert := b.Transport == model.TransportCloud && b.CloudState == model.DeliveryDownloaded
	needRebuild := cloudPendingConvert || b.Stale || b.NotesOutOfSync ||
		b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
	if b.EPUBPath != "" && !generatedByCurrent(filepath.Dir(b.EPUBPath)) {
		needRebuild = true
	}
	if b.CacheDir != "" && !a.noteCountsCurrent(b.CacheDir, b) {
		needRebuild = true
	}
	if needRebuild {
		// Rebuild from the cached base EPUB when possible. A true force
		// update (red dot/file stale) still bypasses the cache below.
		// SyncBook already pulled both note sources above.
		if _, err := a.download(ctx, b, progress, false, true); err != nil {
			return res, err
		}
		b.Stale = true
		root := a.RootPath()
		if root != "" {
			if err := a.USBEligibleForWrite(b); err != nil {
				return res, err
			}
			if err := a.convertAndCopy(ctx, b, root); err != nil {
				return res, err
			}
		}
		// Without a mounted Kindle this is usually a cloud-delivery build: keep
		// the annotated EPUB and let SendCloud upload it. If a USB artifact
		// already exists, however, its staged AZW3 must be refreshed too or the
		// next push would copy pre-sync notes.
		if root == "" && (b.Shelf != "" || stagedReady(b.Staged)) {
			if b.Staged == "" && b.BookID != "" {
				b.Staged = filepath.Join(a.Paths.StageDir, b.BookID+".azw3")
			}
			if err := convert.ConvertBook(ctx, b); err != nil {
				return res, err
			}
			b.LocalAZW3 = stagedReady(b.Staged)
		}
		dir := filepath.Dir(b.EPUBPath)
		if root != "" {
			a.removeIntermediateEPUB(b)
		}
		a.writeNoteCounts(dir, b)
		res.Rebuilt = true
	}

	var records []notes.Record
	if a.RootPath() != "" && len(b.NewNotes) > 0 {
		_, kindleRecords, err := a.Notes(b)
		if err != nil {
			return res, err
		}
		records = append(records, kindleRecords...)
	}
	if local, err := a.loadNotesCache(b.BookID, noteKindMine); err == nil {
		records = append(records, notes.RecordsFromAnnotations(local)...)
	}
	records = notes.Dedup(records)
	if len(records) > 0 {
		missing, present := notes.FilterNotInCloud(records, anns)
		if err := a.MarkNotesSynced(b, present); err != nil {
			return res, err
		}
		tombstones, err := a.noteTombstoneRecords(b.BookID)
		if err != nil {
			return res, fmt.Errorf("读取本地删除记录失败: %w", err)
		}
		dead, deadText, _, _ := tombstoneSets(tombstones)
		cloudHad := a.cloudPresentKeys(b.BookID)
		kept := missing[:0]
		for _, r := range missing {
			if dead[r.Key] || cloudHad[r.Key] || deadText[noteIdentity(r.Text, r.Note)] {
				continue
			}
			kept = append(kept, r)
		}
		missing = kept
		if len(missing) > 0 {
			ok, skipped, failed, err := a.Upload(b, missing)
			res.Uploaded, res.Skipped, res.Failed = ok, skipped, failed
			if err != nil {
				return res, err
			}
		}
	}
	a.removeStandaloneNotes(b)
	return res, a.SaveState()
}

// MarkNotesSynced records notes that already exist in the cloud so they are
// not offered for upload again.
func (a *App) MarkNotesSynced(b *model.Book, records []notes.Record) error {
	if len(records) == 0 {
		return nil
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	ann, _ := a.Ledger["annotations"].(map[string]any)
	if ann == nil {
		ann = map[string]any{}
		a.Ledger["annotations"] = ann
	}
	now := time.Now().Unix()
	for _, r := range records {
		ann[r.Key] = map[string]any{
			"book_id": b.BookID, "text": r.Text,
			"uploaded_at": now, "cloud_present": true,
		}
	}
	return a.saveStateLocked()
}

// Upload pushes exported notes through the native go-weread client. Callers should ensure the
// user is logged in; Upload never launches an interactive login.
func (a *App) Upload(b *model.Book, records []notes.Record) (ok, skipped, failed int, err error) {
	if len(records) == 0 {
		return 0, 0, 0, nil
	}
	if !omni.LoggedIn(a.Paths.StateDir) {
		return 0, 0, len(records), fmt.Errorf("微信读书未登录，无法上传笔记")
	}
	a.mu.Lock()
	settings := a.Settings
	a.mu.Unlock()
	a.stateMu.Lock()
	ledgerCopy := cloneMap(a.Ledger)
	a.stateMu.Unlock()
	save := func() error { return a.mergeLedger(ledgerCopy) }
	ok, skipped, failed, uploadErr := omni.Upload(a.Paths.StateDir, settings, b, records, ledgerCopy, save)
	if mergeErr := a.mergeLedger(ledgerCopy); mergeErr != nil && uploadErr == nil {
		return ok, skipped, failed, mergeErr
	}
	return ok, skipped, failed, uploadErr
}

// mergeLedger publishes annotations written into a snapshot back into the
// live ledger, so a long upload never races catalog snapshots.
func (a *App) mergeLedger(source map[string]any) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	live, _ := a.Ledger["annotations"].(map[string]any)
	if live == nil {
		live = map[string]any{}
		a.Ledger["annotations"] = live
	}
	src, _ := source["annotations"].(map[string]any)
	for k, v := range src {
		live[k] = v
	}
	return a.saveStateLocked()
}

// StartLogin launches the streaming QR login.
func (a *App) StartLogin() (*omni.LoginSession, error) {
	return omni.StartLogin(a.Paths.StateDir)
}

// Cover returns a cached cover image, downloading it with the authenticated
// WeRead session on first use. Non-WeRead hosts never receive the cookie jar.
// An exact URL cache hit avoids the network; per-book fallbacks (older
// PNG, an older URL) are only used when the current URL cannot be fetched, so
// a changed cover URL is not masked by a stale file. They also keep covers
// working offline or while logged out.
func (a *App) Cover(ctx context.Context, b *model.Book) ([]byte, error) {
	if b == nil {
		return nil, fmt.Errorf("无封面")
	}
	if data, ok := a.exactCachedCover(b); ok {
		return data, nil
	}
	if b.CoverURL == "" {
		if data, ok := a.fallbackCachedCover(b); ok {
			return data, nil
		}
		return nil, fmt.Errorf("无封面")
	}
	session := a.session()
	if session == nil {
		if data, ok := a.fallbackCachedCover(b); ok {
			return data, nil
		}
		return nil, fmt.Errorf("无封面")
	}
	sum := sha1.Sum([]byte(b.CoverURL))
	cache := filepath.Join(a.Paths.StateDir, "covers", b.BookID+"-"+hex.EncodeToString(sum[:6])+".img")
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		data, err := session.Asset(b.CoverURL, weread.Origin+"/")
		ch <- result{data, err}
	}()
	var data []byte
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			if data, ok := a.fallbackCachedCover(b); ok {
				return data, nil
			}
			return nil, r.err
		}
		data = r.data
	}
	if !isImageBytes(data) {
		if data, ok := a.fallbackCachedCover(b); ok {
			return data, nil
		}
		return nil, fmt.Errorf("封面不是图片")
	}
	writeImageCache(cache, data)
	return data, nil
}

// exactCachedCover is the fast path for the cover URL currently in the
// catalog. It must not fall back to older URLs: that would hide a changed
// cover from the network fetch below.
func (a *App) exactCachedCover(b *model.Book) ([]byte, bool) {
	if b == nil || b.CoverURL == "" {
		return nil, false
	}
	sum := sha1.Sum([]byte(b.CoverURL))
	exact := filepath.Join(a.Paths.StateDir, "covers", b.BookID+"-"+hex.EncodeToString(sum[:6])+".img")
	if data, err := os.ReadFile(exact); err == nil && isImageBytes(data) {
		return data, true
	}
	return nil, false
}

// fallbackCachedCover finds a usable on-disk cover for b when the current URL
// is unavailable: the older PNG cache (covers/<bookID>.png) or any earlier
// URL-hashed copy for the same book.
func (a *App) fallbackCachedCover(b *model.Book) ([]byte, bool) {
	if b == nil || b.BookID == "" {
		return nil, false
	}
	dir := filepath.Join(a.Paths.StateDir, "covers")
	if data, err := os.ReadFile(filepath.Join(dir, b.BookID+".png")); err == nil && isImageBytes(data) {
		return data, true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	prefix := b.BookID + "-"
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), ".img") {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(dir, entry.Name())); err == nil && isImageBytes(data) {
			return data, true
		}
	}
	return nil, false
}

func isImageBytes(data []byte) bool {
	return len(data) > 0 && strings.HasPrefix(http.DetectContentType(data), "image/")
}

// Close unmounts the Kindle only when this process mounted it.
func (a *App) Close() {
	// The cache store has a single lifecycle owner: publish nil/closed under
	// a.mu before closing, so cacheDB can never hand out a closing store and an
	// in-flight open cannot resurrect it after shutdown.
	a.mu.Lock()
	store := a.cacheStore
	a.cacheStore = nil
	a.cacheClosed = true
	if a.cacheErr == nil {
		a.cacheErr = fmt.Errorf("缓存已关闭")
	}
	mounted, root := a.MountedHere, a.Root
	// Capture-and-clear makes a second concurrent Close a no-op instead of
	// unmounting the same volume twice.
	a.MountedHere = false
	a.Root = NoKindleRoot
	a.mu.Unlock()
	if store != nil {
		// database/sql Close rejects new queries and waits for in-flight ones,
		// so workers that already obtained the store fail closed rather than
		// racing a half-closed file.
		_ = store.Close()
	}
	if mounted && !a.keep {
		kindle.Unmount(root)
	}
}

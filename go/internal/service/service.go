// Package service holds the UI-independent InkBridge workflows shared by the
// CLI, TUI, and GUI. It owns the Kindle mount, state files, WeRead session and
// catalog so each front end does not reimplement the same policy.
package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/kindle"
	"github.com/robinhoo1973/InkBridge/go/internal/library"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// NoKindleRoot is the placeholder Python uses while no Kindle is mounted.
const NoKindleRoot = "__no_kindle__"

// Options control how the app opens.
type Options struct {
	Root      string
	StateDir  string
	Settings  string
	KeepMount bool
	Mount     bool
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

	mu      sync.Mutex
	stateMu sync.Mutex
	keep    bool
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
	app := &App{Root: NoKindleRoot, Paths: paths, keep: opts.KeepMount}
	app.Config = library.DefaultConfig(paths.StateDir)
	app.Config.StageDir = paths.StageDir
	if opts.Root != "" {
		info, err := os.Stat(opts.Root)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("根目录不存在: %s", opts.Root)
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
	app.reloadSessionLocked()
	return app, nil
}

func (a *App) logoutMarker() string {
	return filepath.Join(a.Paths.StateDir, "logged-out")
}

func (a *App) reloadSessionLocked() {
	if _, err := os.Stat(a.logoutMarker()); err == nil {
		a.Session = nil
		return
	}
	session, err := weread.NewSession(a.Settings)
	if err != nil {
		a.Session = nil
		return
	}
	session.EnsureAuth()
	if session.Cookie("wr_skey") == "" {
		a.Session = nil
		return
	}
	a.Session = session
}

// Adopt wraps callers that already resolved the Kindle root, state and
// session (the CLI does this before dispatching to the TUI).
func Adopt(root string, paths config.Paths, st, ledger map[string]any, settings string, session *weread.Session) *App {
	if root == "" {
		root = NoKindleRoot
	}
	app := &App{
		Root: root, Paths: paths, State: st, Ledger: ledger,
		Settings: settings, Session: session,
	}
	app.Config = library.DefaultConfig(paths.StateDir)
	app.Config.StageDir = paths.StageDir
	return app
}

func (a *App) session() *weread.Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Session
}

// HasSession reports whether a WeRead session is available.
func (a *App) HasSession() bool { return a.session() != nil }

// LoadStoredSession loads a persisted native session without clearing the
// logout marker. Used by the TUI to skip the QR page when already logged in.
func (a *App) LoadStoredSession() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reloadSessionLocked()
	return a.Session != nil
}

// ReloadSession picks up fresh native WeRead credentials.
func (a *App) ReloadSession() {
	_ = os.Remove(a.logoutMarker())
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reloadSessionLocked()
}

// Logout clears the in-memory session and persists a logout marker so the
// next launch does not auto-login from an older credential file.
func (a *App) Logout() error {
	a.mu.Lock()
	a.Session = nil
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
		if err := os.MkdirAll(filepath.Dir(cache), 0o755); err == nil {
			tmp := cache + ".part"
			if os.WriteFile(tmp, r.data, 0o644) == nil {
				_ = os.Rename(tmp, cache)
			}
		}
		return r.data, nil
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
	a.reloadSessionLocked()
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
	a.reloadSessionLocked()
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

// SaveState persists the JSON state/ledger using the same formats as Python.
func (a *App) SaveState() error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return a.saveStateLocked()
}

func (a *App) saveStateLocked() error {
	if err := state.Save(a.Paths.StateFile, a.State); err != nil {
		return err
	}
	return state.Save(a.Paths.Ledger, a.Ledger)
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
	return nil
}

// Catalog merges the local cache with the WeRead shelf.
func (a *App) Catalog(withRemote bool) ([]*model.Book, error) {
	session := a.session()
	a.mu.Lock()
	root, cfg := a.Root, a.Config
	a.mu.Unlock()
	stateCopy, ledgerCopy := a.stateSnapshot()
	books, remote, _, err := library.RefreshLibrary(root, stateCopy, ledgerCopy, session, cfg, withRemote && session != nil)
	catalog := library.BuildCatalog(root, books, remote, cfg)
	for _, b := range catalog {
		if cached, loadErr := annotations.Load(a.Paths.StateDir, b.BookID); loadErr == nil {
			b.WereadNotes = len(cached)
		}
		if public, loadErr := annotations.LoadPublic(a.Paths.StateDir, b.BookID); loadErr == nil {
			b.PublicNotes = len(public)
		}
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
		b.NotesOutOfSync = b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
		if b.NotesOutOfSync && (b.CacheDir != "" || localArtifact) {
			// Inline notes require rebuilding the annotated main book.
			b.Stale = true
			if b.Status == "" || b.Status == "已入书架" || b.Status == "已转换待复制" {
				b.Status = "有更新"
			}
		}
	}
	return catalog, err
}

// Refresh clippings and notes for an already loaded catalog.
func (a *App) RefreshNotes(books []*model.Book) {
	clips, _ := clippings.ReadFile(a.Paths.ClipFile(a.Root))
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	library.AttachNotes(books, clips, a.Ledger)
}

// KindleNotes returns all My Clippings entries for b, not only the upload
// pending subset stored in Book.NewNotes.
func (a *App) KindleNotes(b *model.Book) []*model.Clipping {
	root := a.RootPath()
	if root == "" {
		return nil
	}
	clips, err := clippings.ReadFile(a.Paths.ClipFile(root))
	if err != nil {
		return nil
	}
	var out []*model.Clipping
	for _, group := range clippings.GroupAndPair(clips) {
		matched := clippings.MatchGroupToBook([]*model.Book{b}, group.Title, group.Author)
		if matched != nil {
			out = append(out, group.Items...)
		}
	}
	return out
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
	if err := annotations.Save(a.Paths.StateDir, b.BookID, anns); err != nil {
		return
	}
	_, _ = annotations.Export(a.Paths.NotesDir, b, anns)
	b.WereadNotes = len(anns)
	if len(anns) == 0 {
		return
	}
	notesEPUB := filepath.Join(targetDir, convert.FatName(b.Title)+" - 读书笔记.epub")
	_ = epub.BuildNotesBook(b.BookID, b.Title, b.Author, notesEPUB, anns)
}

// noteCounts returns the current my/public note cache sizes.
func (a *App) noteCounts(bookID string) (int, int) {
	mine, err := annotations.Load(a.Paths.StateDir, bookID)
	if err != nil {
		mine = nil
	}
	public, err := annotations.LoadPublic(a.Paths.StateDir, bookID)
	if err != nil {
		public = nil
	}
	return len(mine), len(public)
}

// writeNoteCounts records the note counts used to build the current files.
// Pulling notes does not touch this baseline; only rebuilding does.
func (a *App) writeNoteCounts(dir string, b *model.Book) {
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	if meta == nil {
		meta = map[string]any{}
	}
	mine, public := a.noteCounts(b.BookID)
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
	_ = state.Save(filepath.Join(dir, "metadata.json"), meta)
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
	mine, public := a.noteCounts(b.BookID)
	return fmt.Sprint(meta["my_notes"]) == fmt.Sprint(mine) &&
		fmt.Sprint(meta["public_notes"]) == fmt.Sprint(public)
}

// Download builds the EPUB for b into the KOReader cache when mounted, or the
// pi/state cache otherwise.
func (a *App) Download(ctx context.Context, b *model.Book, progress func(done, total int, label string)) (*model.Book, error) {
	return a.download(ctx, b, progress, false)
}

// download is Download with an optional cache bypass used by the red-dot
// forced update.
func (a *App) download(ctx context.Context, b *model.Book, progress func(done, total int, label string), force bool) (*model.Book, error) {
	targetDir := filepath.Join(a.Paths.StateDir, "epub", b.BookID)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return b, err
	}
	out := filepath.Join(targetDir, convert.FatName(b.Title)+" - full.epub")
	base := filepath.Join(targetDir, "base.epub")
	mine, public := a.noteCounts(b.BookID)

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
			mine, public = a.noteCounts(b.BookID)
			anns, err := annotations.Load(a.Paths.StateDir, b.BookID)
			if err != nil {
				return b, fmt.Errorf("读取我的笔记缓存失败，保留现有文件: %w", err)
			}
			pubs, err := annotations.LoadPublic(a.Paths.StateDir, b.BookID)
			if err != nil {
				return b, fmt.Errorf("读取书友缓存失败，保留现有文件: %w", err)
			}
			if err := epub.AddNotesAppendix(base, out, b.BookID, b.Title, b.Author, anns, pubs); err != nil {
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
			return b, a.saveBookMetadata(targetDir, b, base, mine, public, coverEmbedded)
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
	if err := epub.BuildFromWeRead(session, b.BookID, b.Title, b.Author, base, epub.Options{
		Context:  ctx,
		CoverURL: b.CoverURL,
		Progress: progress,
		Logf:     func(string, ...any) {},
		OnCover:  func(ok bool) { coverEmbedded = ok },
	}); err != nil {
		return b, err
	}
	a.downloadNotes(ctx, b, targetDir)
	mine, public = a.noteCounts(b.BookID)
	anns, err := annotations.Load(a.Paths.StateDir, b.BookID)
	if err != nil {
		return b, fmt.Errorf("读取我的笔记缓存失败: %w", err)
	}
	pubs, err := annotations.LoadPublic(a.Paths.StateDir, b.BookID)
	if err != nil {
		return b, fmt.Errorf("读取书友缓存失败: %w", err)
	}
	if err := epub.AddNotesAppendix(base, out, b.BookID, b.Title, b.Author, anns, pubs); err != nil {
		return b, err
	}
	b.EPUBPath, b.CacheDir, b.Status, b.Stale = out, targetDir, "待转换", true
	return b, a.saveBookMetadata(targetDir, b, base, mine, public, coverEmbedded)
}

func (a *App) saveBookMetadata(dir string, b *model.Book, base string, mine, public int, coverEmbedded bool) error {
	meta := map[string]any{
		"book_id": b.BookID, "title": b.Title, "author": b.Author,
		"format": "epub", "cached_full_book": b.EPUBPath, "cached_file": b.EPUBPath,
		"base_epub": base, "cached_chapters": map[string]any{}, "source": "weread-network",
		"cover": b.CoverURL, "coverUrl": b.CoverURL,
		"cover_embedded": coverEmbedded,
		"my_notes":       mine,
		"public_notes":   public,
		"downloaded_at":  time.Now().Unix(),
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
// and AZW3 caches, rebuild both, and refresh the companion notes book.
func (a *App) ForceUpdate(ctx context.Context, b *model.Book, progress func(done, total int, label string)) error {
	if !a.HasSession() {
		return fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	// Public content is best-effort; the main book rebuild must still run if
	// one community endpoint is unavailable.
	_, _ = a.PullPublicNotes(ctx, b)
	if _, err := a.download(ctx, b, progress, true); err != nil {
		return err
	}
	b.Stale = true
	if root := a.RootPath(); root != "" {
		if err := a.convertAndCopy(ctx, b, root); err != nil {
			return err
		}
	} else if err := convert.ConvertBook(ctx, b); err != nil {
		return err
	}
	dir := filepath.Dir(b.EPUBPath)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	_, _ = a.BuildNotesBook(ctx, b, nil)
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
	if b.EPUBPath == "" {
		if stagedReady(b.Staged) && !b.Stale {
			if err := convert.CopyBookToShelf(b, root); err != nil {
				return err
			}
			_, _ = a.BuildNotesBook(ctx, b, nil)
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
	// Deliver the companion notes book alongside the book when notes exist.
	_, _ = a.BuildNotesBook(ctx, b, nil)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	return a.SaveState()
}

// PrepareKindle downloads and converts when no Kindle is attached, leaving an
// AZW3 in the staging directory.
func (a *App) PrepareKindle(ctx context.Context, b *model.Book) error {
	if b.EPUBPath == "" {
		if stagedReady(b.Staged) && !b.Stale {
			_, _ = a.BuildNotesBook(ctx, b, nil)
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
		_, _ = a.BuildNotesBook(ctx, b, nil)
		a.removeIntermediateEPUB(b)
		a.writeNoteCounts(dir, b)
		return nil
	}
	if err := convert.ConvertBook(ctx, b); err != nil {
		return err
	}
	_, _ = a.BuildNotesBook(ctx, b, nil)
	a.removeIntermediateEPUB(b)
	a.writeNoteCounts(dir, b)
	return nil
}

// DeleteKOReader removes the EPUB and KOReader sidecar for b.
func (a *App) DeleteKOReader(b *model.Book) error {
	if b.EPUBPath != "" {
		_ = os.Remove(b.EPUBPath)
		sidecar := strings.TrimSuffix(b.EPUBPath, filepath.Ext(b.EPUBPath)) + ".sdr"
		_ = os.RemoveAll(sidecar)
	}
	if b.CacheDir != "" {
		_ = os.Remove(filepath.Join(b.CacheDir, convert.FatName(b.Title)+" - 读书笔记.epub"))
	}
	_ = os.Remove(filepath.Join(a.Paths.StageDir, b.BookID+"-notes.azw3"))
	b.EPUBPath = ""
	b.OnKOReader = false
	b.Status = "待转换"
	return nil
}

// DeleteKindle removes the shelf AZW3, its .sdr directory, and the local
// offline copies (the staged AZW3 and the companion notes book). Removing the
// staged file too is what makes the card's AZW3 indicator go gray immediately
// instead of still reporting an offline copy that the user asked to delete.
func (a *App) DeleteKindle(b *model.Book) error {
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
		if err := os.Remove(staged); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除本地 AZW3 失败: %w", err)
		}
	}
	if b.Shelf != "" {
		// The main AZW3 must really disappear before the catalog is told it
		// did: a locked/read-only mount used to report success and then the
		// next scan restored the green icon.
		if err := os.Remove(b.Shelf); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除 Kindle 文件失败: %w", err)
		}
		sidecar := filepath.Join(filepath.Dir(b.Shelf), strings.TrimSuffix(filepath.Base(b.Shelf), filepath.Ext(b.Shelf))+".sdr")
		_ = os.RemoveAll(sidecar)
		notesShelf := filepath.Join(filepath.Dir(b.Shelf), convert.FatName(b.Title+" - 读书笔记")+".azw3")
		_ = os.Remove(notesShelf)
		_ = os.RemoveAll(strings.TrimSuffix(notesShelf, filepath.Ext(notesShelf)) + ".sdr")
	}
	_ = os.Remove(filepath.Join(a.Paths.StageDir, b.BookID+"-notes.azw3"))
	b.Shelf = ""
	b.Staged = ""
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
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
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
	if err := annotations.Save(a.Paths.StateDir, b.BookID, anns); err != nil {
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
	var saveErr error
	if pullErr == nil || len(anns) > 0 {
		saveErr = annotations.SavePublic(a.Paths.StateDir, b.BookID, anns)
		if saveErr == nil {
			_, saveErr = annotations.ExportPublic(a.Paths.NotesDir, b, anns)
		}
	}
	b.PublicNotes = len(anns)
	if saveErr != nil {
		if pullErr != nil {
			return anns, fmt.Errorf("%v；保存书友笔记失败: %w", pullErr, saveErr)
		}
		return anns, fmt.Errorf("保存书友笔记失败: %w", saveErr)
	}
	return anns, pullErr
}

// CachedNotes reads the last pulled cloud notes without touching the network.
func (a *App) CachedNotes(b *model.Book) ([]model.Annotation, error) {
	return annotations.Load(a.Paths.StateDir, b.BookID)
}

// CachedPublicNotes reads the separate read-only public-notes cache.
func (a *App) CachedPublicNotes(b *model.Book) ([]model.Annotation, error) {
	return annotations.LoadPublic(a.Paths.StateDir, b.BookID)
}

// ExportCachedNotes writes Markdown/JSON for an explicit note list.
func (a *App) ExportCachedNotes(b *model.Book, anns []model.Annotation) (string, error) {
	return annotations.Export(a.Paths.NotesDir, b, anns)
}

// BuildNotesBook generates a standalone "读书笔记" EPUB and converts it to
// AZW3. When a Kindle is mounted the AZW3 is copied to documents; otherwise it
// stays in the staging directory. The original book and its .sdr are untouched.
func (a *App) BuildNotesBook(ctx context.Context, b *model.Book, anns []model.Annotation) (string, error) {
	if len(anns) == 0 {
		var err error
		anns, err = a.CachedNotes(b)
		if err != nil {
			return "", err
		}
	}
	public, _ := annotations.LoadPublic(a.Paths.StateDir, b.BookID)
	if len(anns) == 0 && len(public) == 0 {
		return "", fmt.Errorf("没有可生成的微信读书笔记: %s", b.Title)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(a.Paths.NotesDir, 0o755); err != nil {
		return "", err
	}
	epubPath := filepath.Join(a.Paths.NotesDir, b.BookID, "weread-notes.epub")
	if err := epub.BuildNotesBookWithPublic(b.BookID, b.Title, b.Author, epubPath, anns, public); err != nil {
		return "", err
	}
	nb := &model.Book{
		BookID:   b.BookID + "-notes",
		Title:    b.Title + " - 读书笔记",
		Author:   b.Author,
		EPUBPath: epubPath,
		Staged:   filepath.Join(a.Paths.StageDir, b.BookID+"-notes.azw3"),
		Source:   "weread-notes",
	}
	if err := convert.ConvertBook(ctx, nb); err != nil {
		return "", err
	}
	a.mu.Lock()
	root := a.Root
	a.mu.Unlock()
	if root != "" && root != NoKindleRoot {
		if err := convert.CopyBookToShelf(nb, root); err != nil {
			return nb.Staged, err
		}
		return nb.Shelf, nil
	}
	return nb.Staged, nil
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

// SyncBookResult summarizes one queued full sync.
type SyncBookResult struct {
	MyNotes, PublicNotes      int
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
	if publicErr != nil {
		res.PublicErr = publicErr.Error()
	}

	// Inline notes are part of the main AZW3, so a note change must rebuild
	// the annotated book. The cached base EPUB avoids fetching chapters again.
	needRebuild := b.Stale || b.NotesOutOfSync ||
		b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
	if b.EPUBPath != "" && !generatedByCurrent(filepath.Dir(b.EPUBPath)) {
		needRebuild = true
	}
	if needRebuild {
		// Rebuild from the cached base EPUB when possible. A true force
		// update (red dot/file stale) still bypasses the cache below.
		if _, err := a.download(ctx, b, progress, false); err != nil {
			return res, err
		}
		b.Stale = true
		if root := a.RootPath(); root != "" {
			if err := a.convertAndCopy(ctx, b, root); err != nil {
				return res, err
			}
		} else if err := convert.ConvertBook(ctx, b); err != nil {
			return res, err
		}
		dir := filepath.Dir(b.EPUBPath)
		a.removeIntermediateEPUB(b)
		a.writeNoteCounts(dir, b)
		_, _ = a.BuildNotesBook(ctx, b, nil)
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
	if local, err := annotations.Load(a.Paths.StateDir, b.BookID); err == nil {
		records = append(records, notes.RecordsFromAnnotations(local)...)
	}
	records = notes.Dedup(records)
	if len(records) > 0 {
		missing, present := notes.FilterNotInCloud(records, anns)
		if err := a.MarkNotesSynced(b, present); err != nil {
			return res, err
		}
		if len(missing) > 0 {
			ok, skipped, failed, err := a.Upload(b, missing)
			res.Uploaded, res.Skipped, res.Failed = ok, skipped, failed
			if err != nil {
				return res, err
			}
		}
	}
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
// An exact URL cache hit avoids the network; per-book fallbacks (legacy Python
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
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err == nil {
		tmp := cache + ".part"
		if os.WriteFile(tmp, data, 0o644) == nil {
			_ = os.Rename(tmp, cache)
		}
	}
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
// is unavailable: the legacy Python PNG (covers/<bookID>.png) or any earlier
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

// Login returns the streaming login helper; tests can replace it.
var Login = func(a *App) (*omni.LoginSession, error) { return a.StartLogin() }

// Close unmounts the Kindle only when this process mounted it.
func (a *App) Close() {
	a.mu.Lock()
	mounted, root := a.MountedHere, a.Root
	a.mu.Unlock()
	if mounted && !a.keep {
		kindle.Unmount(root)
	}
}

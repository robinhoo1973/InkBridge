//go:build e2e

package gui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"

	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
)

// E2EBounds is a read-only widget rectangle in canvas coordinates.
type E2EBounds struct {
	Found   bool    `json:"found"`
	Visible bool    `json:"visible"`
	X       float32 `json:"x"`
	Y       float32 `json:"y"`
	Width   float32 `json:"width"`
	Height  float32 `json:"height"`
}

// E2ESnapshot is the deliberately narrow GUI observation surface. It must not
// contain titles, note text, account IDs, credentials, or file paths.
type E2ESnapshot struct {
	Version              string               `json:"version"`
	PID                  int                  `json:"pid"`
	Phase                string               `json:"phase"`
	Seq                  uint64               `json:"seq"`
	Shown                bool                 `json:"shown"`
	Maximized            bool                 `json:"maximized"`
	Minimized            bool                 `json:"minimized"`
	FirstCardHover       bool                 `json:"first_card_hovered"`
	CatalogCount         int                  `json:"catalog_count"`
	FirstCardFingerprint string               `json:"first_card_fingerprint"`
	Busy                 bool                 `json:"busy"`
	JobsBusy             bool                 `json:"jobs_busy"`
	LoginActive          bool                 `json:"login_active"`
	DetailOpen           bool                 `json:"detail_open"`
	DetailTab            string               `json:"detail_tab"`
	BookFingerprint      string               `json:"selected_book_fingerprint,omitempty"`
	GuideActive          bool                 `json:"guide_active"`
	DialogOpen           bool                 `json:"dialog_open"`
	Window               E2EWindow            `json:"window"`
	Widgets              map[string]E2EBounds `json:"widgets"`
	Updated              string               `json:"updated"`
}

// E2EWindow is the window canvas geometry and scale, not an OS path.
type E2EWindow struct {
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
	Scale  float32 `json:"scale"`
}

// RunE2E runs the real GUI startup path and writes a read-only snapshot file.
// The e2e build tag keeps this entire file out of the shipped binary.
func RunE2E(opts service.Options, snapshotPath string) int {
	if snapshotPath == "" {
		fmt.Fprintln(os.Stderr, "e2e snapshot path is required")
		return 2
	}
	var shown atomic.Bool
	return run(opts, func(u *ui) {
		// Keep the test build distinguishable from an already-running
		// production window. The adapter binds to this title, so it cannot
		// drive or read a user's installed app.
		if u.win != nil {
			u.win.SetTitle(u.win.Title() + " [e2e]")
		}
		startE2ESnapshotWriter(u, snapshotPath, &shown)
	}, func() {
		shown.Store(true)
	})
}

func startE2ESnapshotWriter(u *ui, path string, shown *atomic.Bool) {
	var seq atomic.Uint64
	write := func() {
		var snap E2ESnapshot
		done := make(chan struct{})
		fyne.Do(func() {
			defer close(done)
			snap = captureE2ESnapshot(u)
			snap.Seq = seq.Add(1)
			snap.Shown = shown != nil && shown.Load()
		})
		select {
		case <-done:
			_ = writeE2ESnapshot(path, snap)
		case <-time.After(2 * time.Second):
		}
	}
	write()
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			if u.isClosed() {
				return
			}
			write()
		}
	}()
}

func captureE2ESnapshot(u *ui) (snap E2ESnapshot) {
	defer func() {
		if recover() != nil {
			snap = E2ESnapshot{Version: version.String(), Phase: "unavailable"}
		}
	}()
	snap.Version = version.String()
	snap.PID = os.Getpid()
	if u.win != nil && u.win.Canvas() != nil {
		size := u.win.Canvas().Size()
		snap.Window = E2EWindow{Width: size.Width, Height: size.Height, Scale: u.win.Canvas().Scale()}
		snap.DialogOpen = len(u.win.Canvas().Overlays().List()) > 0
	}
	snap.Busy = u.jobsBusy() || (u.progressHost != nil && u.progressHost.Visible())
	snap.JobsBusy = u.jobsBusy()
	snap.Maximized = u.maximized
	snap.Minimized = u.windowHidden.Load()
	if c := u.firstCatalogCard(); c != nil {
		snap.FirstCardHover = c.hovered
	}
	snap.CatalogCount = len(u.catalog)
	if c := u.firstCatalogCard(); c != nil && c.book != nil {
		snap.FirstCardFingerprint = bookFingerprint(c.book.BookID)
	}
	snap.LoginActive = u.loginActive || (u.loginOverlay != nil && u.loginOverlay.Visible())
	snap.DetailOpen = u.detail != nil && u.detail.visible
	snap.DetailTab = detailTabName(u.detail)
	if u.detail != nil && u.detail.book != nil {
		snap.BookFingerprint = bookFingerprint(u.detail.book.BookID)
	}
	snap.GuideActive = u.guide != nil && u.guide.visible
	switch {
	case snap.LoginActive:
		snap.Phase = "login"
	case snap.DetailOpen:
		snap.Phase = "detail"
	case snap.GuideActive:
		snap.Phase = "guide"
	case snap.DialogOpen:
		snap.Phase = "dialog"
	default:
		snap.Phase = "catalog"
	}
	snap.Widgets = map[string]E2EBounds{}
	addE2EWidget(u, snap.Widgets, "login_chip", u.activeLoginChip())
	addE2EWidget(u, snap.Widgets, "kindle_chip", u.activeKindleChip())
	addE2EWidget(u, snap.Widgets, "cloud_chip", u.activeCloudChip())
	addE2EWidget(u, snap.Widgets, "search", u.search)
	addE2EWidget(u, snap.Widgets, "refresh", u.refreshBtn)
	addE2EWidget(u, snap.Widgets, "notes", u.notesBtn)
	addE2EWidget(u, snap.Widgets, "detail_button", u.detailBtn)
	addE2EWidget(u, snap.Widgets, "progress", u.progressBtn)
	addE2EWidget(u, snap.Widgets, "queue", u.queueBtn)
	addE2EWidget(u, snap.Widgets, "guide_button", u.guideBtn)
	if u.guide != nil {
		addE2EWidget(u, snap.Widgets, "guide_skip", u.guide.skip)
	}
	addE2EWidget(u, snap.Widgets, "account_logout", u.accountLogout)
	addE2EWidget(u, snap.Widgets, "confirm_yes", e2eConfirmWidget())
	addE2EWidget(u, snap.Widgets, "avatar", u.avatar)
	addE2EWidget(u, snap.Widgets, "window_minimize", u.minBtn)
	addE2EWidget(u, snap.Widgets, "window_maximize", u.maxBtn)
	addE2EWidget(u, snap.Widgets, "window_close", u.closeBtn)
	addE2EWidget(u, snap.Widgets, "first_card", u.firstCatalogCard())
	addE2EWidget(u, snap.Widgets, "first_download", u.firstDownloadTarget())
	addE2EWidget(u, snap.Widgets, "last_card", u.lastCatalogCard())
	addE2EWidget(u, snap.Widgets, "login_overlay", u.loginOverlay)
	addE2EWidget(u, snap.Widgets, "login_qr", u.loginQR)
	addE2EWidget(u, snap.Widgets, "login_retry", u.loginRetry)
	if u.detail != nil {
		addE2EWidget(u, snap.Widgets, "detail_panel", u.detail.surface)
		addE2EWidget(u, snap.Widgets, "detail_sheet", u.detail.sheet)
		addE2EWidget(u, snap.Widgets, "detail_close", u.detail.closeBtn)
		addE2EWidget(u, snap.Widgets, "detail_download", u.detail.downloadBtn)
		addE2EWidget(u, snap.Widgets, "detail_sync", u.detail.syncBtn)
		addE2EWidget(u, snap.Widgets, "detail_delete", u.detail.deleteBtn)
		addE2EWidget(u, snap.Widgets, "detail_cancel", u.detail.cancelBtn)
		for i, name := range []string{"overview", "mine", "public"} {
			if i < len(u.detail.segButtons) {
				addE2EWidget(u, snap.Widgets, "detail_tab_"+name, u.detail.segButtons[i])
			}
		}
	}
	snap.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	return snap
}

func bookFingerprint(bookID string) string {
	sum := sha256.Sum256([]byte(bookID))
	return fmt.Sprintf("%x", sum[:8])
}

func (u *ui) firstCatalogCard() *bookCard {
	if u == nil {
		return nil
	}
	for _, b := range u.gridBooks {
		if b == nil {
			continue
		}
		card := u.cards[b.BookID]
		if card != nil && card.Visible() && u.inCatalogViewport(card) {
			return card
		}
	}
	return nil
}

func (u *ui) lastCatalogCard() *bookCard {
	if u == nil {
		return nil
	}
	for i := len(u.gridBooks) - 1; i >= 0; i-- {
		b := u.gridBooks[i]
		if b == nil {
			continue
		}
		card := u.cards[b.BookID]
		if card != nil && card.Visible() && u.inCatalogViewport(card) {
			return card
		}
	}
	return nil
}

func (u *ui) lastVisibleCard() *bookCard {
	if u == nil {
		return nil
	}
	for i := len(u.gridBooks) - 1; i >= 0; i-- {
		b := u.gridBooks[i]
		if b == nil {
			continue
		}
		card := u.cards[b.BookID]
		if card == nil || card.cover == nil || !card.cover.Visible() {
			continue
		}
		if u.inCatalogViewport(card.cover) {
			return card
		}
	}
	return nil
}

func addE2EWidget(u *ui, out map[string]E2EBounds, name string, obj fyne.CanvasObject) {
	if obj == nil {
		return
	}
	v := reflect.ValueOf(obj)
	if v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	b := E2EBounds{Visible: obj.Visible(), Width: obj.Size().Width, Height: obj.Size().Height}
	if pos, ok := u.objectPosition(obj); ok {
		b.Found = true
		b.X, b.Y = pos.X, pos.Y
	}
	out[name] = b
}

func detailTabName(p *detailPanel) string {
	if p == nil {
		return ""
	}
	switch p.section {
	case detailMine:
		return "mine"
	case detailPublic:
		return "public"
	default:
		return "overview"
	}
}

func writeE2ESnapshot(path string, snap E2ESnapshot) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink snapshot path")
	}
	tmp, err := os.CreateTemp(dir, ".inkbridge-e2e-snapshot-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := json.NewEncoder(tmp).Encode(snap); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

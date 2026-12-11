package gui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
)

type detailSection int

const (
	detailOverview detailSection = iota
	detailMine
	detailPublic
)

// detailPanel is the read-only book dossier. It intentionally has no note
// selection, export, upload, sync, or push controls; those stay outside this
// surface.
type detailPanel struct {
	u       *ui
	surface *detailSurface
	scrim   *detailScrim
	sheet   *detailSheet

	title    *widget.Label
	author   *widget.Label
	cover    *canvas.Image
	coverBg  *canvas.Rectangle
	coverTxt *canvas.Text
	chips    *fyne.Container
	closeBtn *detailFocusButton
	actions  *fyne.Container

	downloadBtn *detailFocusButton
	syncBtn     *detailFocusButton
	deleteBtn   *detailFocusButton
	cancelBtn   *detailFocusButton

	segButtons [3]*detailFocusButton
	segBar     *fyne.Container

	overviewBox *fyne.Container
	mineBox     *fyne.Container
	publicBox   *fyne.Container
	bodyStack   *fyne.Container
	scroll      *container.Scroll

	rating       *widget.Label
	meta         *widget.Label
	intro        *widget.Label
	introBtn     *detailFocusButton
	infoStatus   *widget.Label
	downloadHint *widget.Label
	social       *widget.Label
	sheetBg      *fyne.Container
	bg           *canvas.Rectangle

	book              *model.Book
	section           detailSection
	info              *model.BookInfo
	anns              []model.Annotation
	public            []model.Annotation
	mineLimit         int
	publicLimit       int
	mineShown         int
	publicShown       int
	mineLastChapter   string
	mineMore          fyne.CanvasObject
	publicMore        fyne.CanvasObject
	publicGroups      []publicGroup
	annErr            string
	publicErr         string
	introExpanded     bool
	infoLoading       bool
	cacheLoaded       bool
	noteSeq           int64
	visible           bool
	closing           bool
	dirty             [3]bool
	anim              *fyne.Animation
	gen               atomic.Int64
	infoGen           atomic.Int64
	wg                sync.WaitGroup // cache/book-info goroutines; tests drain it
	inputBlockUntil   time.Time
	workspaceDisabled []fyne.Disableable
	workspacePrev     []bool

	cardBg color.Color
	line   color.Color
}

// detailFocusButton keeps keyboard handling inside the modal. Fyne delivers
// Tab to the focus manager before the focused widget sees it, so a plain
// button would let focus escape behind the scrim; AcceptsTab keeps it here and
// forwards Escape, arrows, and Tab to the panel.
type detailFocusButton struct {
	widget.BaseWidget
	btn       *widget.Button
	panel     *detailPanel
	shiftDown bool
}

func newDetailFocusButton(btn *widget.Button, p *detailPanel) *detailFocusButton {
	b := &detailFocusButton{btn: btn, panel: p}
	b.ExtendBaseWidget(b)
	return b
}

// CreateRenderer hosts the real Button as a child. The wrapper stays the
// object mounted in the canvas tree, while the Button remains renderable so
// theme, focus, and text refreshes reach the visible control.
func (b *detailFocusButton) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(b.btn)
}

func (b *detailFocusButton) SetText(text string)               { b.btn.SetText(text) }
func (b *detailFocusButton) SetImportance(v widget.Importance) { b.btn.Importance = v }
func (b *detailFocusButton) AcceptsTab() bool                  { return true }

func (b *detailFocusButton) Refresh() {
	b.btn.Refresh()
	b.BaseWidget.Refresh()
}

func (b *detailFocusButton) FocusGained() {
	b.btn.FocusGained()
	b.Refresh()
}

func (b *detailFocusButton) FocusLost() {
	b.shiftDown = false
	b.btn.FocusLost()
	b.Refresh()
}

// KeyDown/KeyUp track Shift so Shift+Tab can traverse the modal backwards.
// Fyne's KeyEvent carries no modifier state, so the wrapper must remember it.
func (b *detailFocusButton) KeyDown(ev *fyne.KeyEvent) {
	if ev != nil && (ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight) {
		b.shiftDown = true
	}
}

func (b *detailFocusButton) KeyUp(ev *fyne.KeyEvent) {
	if ev != nil && (ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight) {
		b.shiftDown = false
	}
}

func (b *detailFocusButton) TypedRune(rune) {}

func (b *detailFocusButton) TypedKey(ev *fyne.KeyEvent) {
	if ev == nil {
		return
	}
	if ev.Name == fyne.KeyTab {
		if b.shiftDown {
			b.panel.focusPrev()
		} else {
			b.panel.focusNext()
		}
		return
	}
	if b.panel != nil && b.panel.handleKey(ev) {
		return
	}
	if ev.Name == fyne.KeyReturn {
		b.btn.Tapped(nil)
		b.keepFocus()
		return
	}
	b.btn.TypedKey(ev)
	b.keepFocus()
}

// keepFocus restores the ring after Button.Tapped clears focus by design.
func (b *detailFocusButton) keepFocus() {
	if b.panel == nil || !b.panel.visible || b.panel.closing {
		return
	}
	if b.panel.u == nil || b.panel.u.win == nil || b.panel.u.win.Canvas() == nil {
		return
	}
	b.panel.u.win.Canvas().Focus(b)
}

func (u *ui) buildDetailPanel() {
	p := &detailPanel{u: u, section: detailOverview}
	p.bg = canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	p.sheetBg = container.NewStack(p.bg)

	p.title = widget.NewLabel("")
	p.title.Truncation = fyne.TextTruncateEllipsis
	p.title.TextStyle = fyne.TextStyle{Bold: true}
	p.title.SizeName = theme.SizeNameHeadingText
	p.author = widget.NewLabel("")
	p.author.Truncation = fyne.TextTruncateEllipsis
	p.author.SizeName = theme.SizeNameCaptionText
	p.coverBg = canvas.NewRectangle(hex("#1e3a8a"))
	p.coverBg.CornerRadius = 6
	p.coverBg.SetMinSize(fyne.NewSize(88, 124))
	p.cover = canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	p.cover.FillMode = canvas.ImageFillContain
	p.cover.ScaleMode = canvas.ImageScaleFastest
	p.cover.CornerRadius = 6
	p.cover.SetMinSize(fyne.NewSize(88, 124))
	p.cover.Hide()
	p.coverTxt = canvas.NewText("书", color.White)
	p.coverTxt.TextSize = 28
	p.coverTxt.Alignment = fyne.TextAlignCenter
	coverBox := container.NewGridWrap(fyne.NewSize(88, 124), container.NewStack(p.coverBg, p.cover, container.NewCenter(p.coverTxt)))
	p.coverTxt.Resize(fyne.NewSize(88, 124))
	p.coverTxt.Move(fyne.NewPos(0, 0))

	p.closeBtn = newDetailFocusButton(widget.NewButtonWithIcon("", theme.CancelIcon(), u.hideBookDetail), p)

	p.downloadBtn = newDetailFocusButton(widget.NewButtonWithIcon("下载", theme.DownloadIcon(), func() {
		if p.book != nil {
			p.u.downloadBook(p.book)
		}
	}), p)
	p.downloadBtn.SetImportance(widget.HighImportance)
	p.syncBtn = newDetailFocusButton(widget.NewButtonWithIcon("同步", theme.ViewRefreshIcon(), func() {
		if p.book != nil {
			p.u.forceUpdate(p.book)
		}
	}), p)
	p.deleteBtn = newDetailFocusButton(widget.NewButtonWithIcon("删除", theme.DeleteIcon(), func() {
		if p.book != nil {
			p.u.confirmDeleteKindle(p.book)
		}
	}), p)
	p.deleteBtn.SetImportance(widget.DangerImportance)
	p.cancelBtn = newDetailFocusButton(widget.NewButtonWithIcon("取消", theme.CancelIcon(), func() {
		if p.book != nil {
			p.u.cancelBookJob(p.book)
		}
	}), p)
	p.cancelBtn.SetImportance(widget.DangerImportance)
	p.actions = container.NewHBox(p.downloadBtn, p.syncBtn, p.deleteBtn, p.cancelBtn)
	p.closeBtn.SetImportance(widget.LowImportance)
	topTitle := widget.NewLabelWithStyle("书籍详情", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	topTitle.SizeName = theme.SizeNameSubHeadingText
	top := container.NewBorder(nil, nil, topTitle,
		container.NewHBox(layout.NewSpacer(), p.actions, container.NewGridWrap(fyne.NewSize(36, 36), p.closeBtn)))
	p.chips = container.NewHBox()
	hero := container.NewBorder(nil, nil, coverBox, nil,
		container.NewVBox(p.title, p.author, p.chips))

	labels := []string{"概览", "我的 0", "书友 0"}
	for i := range labels {
		section := detailSection(i)
		btn := widget.NewButton(labels[i], func() {
			p.setSection(section)
			// Button.Tapped clears focus; keep the keyboard ring inside the
			// sheet after a mouse or keyboard activation.
			if p.visible && p.u.win != nil && p.u.win.Canvas() != nil {
				p.u.win.Canvas().Focus(p.segButtons[section])
			}
		})
		btn.Importance = widget.LowImportance
		p.segButtons[i] = newDetailFocusButton(btn, p)
	}
	p.segBar = container.NewGridWithColumns(3, p.segButtons[0], p.segButtons[1], p.segButtons[2])

	p.rating = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	p.rating.SizeName = theme.SizeNameSubHeadingText
	p.meta = widget.NewLabel("")
	p.meta.Wrapping = fyne.TextWrapWord
	p.meta.SizeName = theme.SizeNameCaptionText
	p.intro = widget.NewLabel("")
	p.intro.Wrapping = fyne.TextWrapWord
	p.introBtn = newDetailFocusButton(widget.NewButton("展开全文", func() {
		p.toggleIntro()
		if p.visible && p.u.win != nil && p.u.win.Canvas() != nil {
			if p.introBtn.Visible() {
				p.u.win.Canvas().Focus(p.introBtn)
			} else {
				p.u.win.Canvas().Focus(p.segButtons[p.section])
			}
		}
	}), p)
	p.introBtn.SetImportance(widget.LowImportance)
	p.infoStatus = widget.NewLabel("")
	p.infoStatus.Wrapping = fyne.TextWrapWord
	p.infoStatus.SizeName = theme.SizeNameCaptionText
	p.downloadHint = widget.NewLabel("本书尚未下载到本地；简介与书友内容来自微信读书云端，可能仍在同步。")
	p.downloadHint.Wrapping = fyne.TextWrapWord
	p.downloadHint.SizeName = theme.SizeNameCaptionText
	p.downloadHint.Hide()
	p.social = widget.NewLabel("")
	p.social.Wrapping = fyne.TextWrapWord

	p.overviewBox = container.New(layout.NewCustomPaddedVBoxLayout(12),
		p.downloadHint,
		p.rating,
		p.meta,
		widget.NewSeparator(),
		detailHeading("内容简介", theme.Color(theme.ColorNamePrimary)),
		p.intro,
		p.introBtn,
		p.infoStatus,
		widget.NewSeparator(),
		detailHeading("书友怎么说", publicAccent(p.u.dark)),
		p.social,
	)
	p.mineBox = container.New(layout.NewCustomPaddedVBoxLayout(12))
	p.publicBox = container.New(layout.NewCustomPaddedVBoxLayout(12))
	p.bodyStack = container.NewStack(p.overviewBox, p.mineBox, p.publicBox)
	p.scroll = container.NewVScroll(p.bodyStack)

	p.sheetBg = container.NewStack(p.bg, container.New(layout.NewCustomPaddedLayout(16, 20, 24, 24),
		container.NewBorder(
			container.NewVBox(top, widget.NewSeparator(), hero, widget.NewSeparator(), p.segBar, widget.NewSeparator()),
			nil, nil, nil, p.scroll,
		)))
	p.sheetBg.Resize(fyne.NewSize(500, 700))
	p.sheet = &detailSheet{content: p.sheetBg, panel: p}
	p.sheet.ExtendBaseWidget(p.sheet)
	p.scrim = newDetailScrim(u.hideBookDetail)
	p.surface = &detailSurface{panel: p, sheet: p.sheet, scrim: p.scrim, width: 500}
	p.surface.ExtendBaseWidget(p.surface)
	p.surface.Hide()
	u.detail = p
	p.applyTheme()
}

// renderSection builds only the requested section. Hidden sections are marked
// dirty and built on activation, so a 500-note public list costs nothing while
// the overview tab is open.
func (p *detailPanel) renderSection(section detailSection) {
	switch section {
	case detailMine:
		p.renderMine()
	case detailPublic:
		p.renderPublic()
	default:
		p.renderOverview()
	}
	p.dirty[section] = false
}

func (p *detailPanel) activeBox() fyne.CanvasObject {
	switch p.section {
	case detailMine:
		return p.mineBox
	case detailPublic:
		return p.publicBox
	default:
		return p.overviewBox
	}
}

func (p *detailPanel) showBook(b *model.Book, section detailSection) {
	if b == nil {
		return
	}
	gen := p.gen.Add(1)
	p.book = b
	p.noteSeq = p.u.notesSeq.Load()
	p.section = section
	p.info = nil
	p.infoLoading = false
	p.setInfoStatus("")
	p.anns = nil
	p.public = nil
	p.mineLimit = detailPageSize
	p.publicLimit = detailPageSize
	p.annErr = ""
	p.publicErr = ""
	p.cacheLoaded = false
	p.introExpanded = false
	p.cover.Image = nil
	p.cover.Hide()
	p.coverBg.Show()
	p.coverTxt.Show()
	if p.anim != nil {
		p.anim.Stop()
		p.anim = nil
	}
	p.closing = false
	p.visible = true
	p.updateHeader()
	p.dirty = [3]bool{true, true, true}
	p.renderSection(section)
	p.setSection(section)
	p.surface.left = p.shouldOpenLeft(b)
	p.surface.width = detailPanelWidth(p.u.win.Canvas().Size().Width)
	p.surface.offset = p.surface.width
	p.inputBlockUntil = time.Now().Add(320 * time.Millisecond)
	p.scrim.guard = func() bool { return time.Now().Before(p.inputBlockUntil) }
	p.surface.Show()
	if p.u.workspace != nil {
		if size := p.u.workspace.Size(); size.Width > 0 && size.Height > 0 {
			p.surface.Resize(size)
		}
	}
	p.disableWorkspace()
	p.startSlide()
	p.u.selectBook(b)
	if p.u.resizeOverlay != nil {
		p.u.resizeOverlay.Hide()
	}
	// Move focus into the sheet so typing cannot reach the search field
	// behind the scrim. The section buttons forward Escape/arrows/Tab, which
	// keeps the modal keyboard behaviour independent of the canvas fallback.
	// The surface renderer is created on the next frame, so focus must be
	// deferred until the sheet is part of the canvas tree.
	if canvas := p.u.win.Canvas(); canvas != nil {
		button := p.segButtons[p.section]
		fyne.Do(func() {
			if p.visible && !p.closing && p.section == section {
				canvas.Focus(button)
			}
		})
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.load(gen, b)
	}()
}

// shouldOpenLeft keeps the selected card visible when the right-hand sheet
// would cover it. The sheet is modal, so changing selection afterwards is not
// possible; choosing the side up front is the only non-destructive option.
func (p *detailPanel) shouldOpenLeft(b *model.Book) bool {
	if p == nil || p.u == nil || b == nil || p.u.win == nil || p.u.win.Canvas() == nil {
		return false
	}
	card := p.u.cards[b.BookID]
	if card == nil {
		return false
	}
	canvasW := p.u.win.Canvas().Size().Width
	if canvasW <= 0 {
		return false
	}
	pos := p.u.app.Driver().AbsolutePositionForObject(card)
	return pos.X+card.Size().Width > canvasW-detailPanelWidth(canvasW)
}

func (p *detailPanel) hide() {
	if !p.visible || p.closing {
		return
	}
	p.gen.Add(1)
	p.infoGen.Add(1)
	p.visible = false
	p.infoLoading = false
	if p.anim != nil {
		p.anim.Stop()
		p.anim = nil
	}
	if !p.u.app.Settings().ShowAnimations() {
		p.hideNow()
		return
	}
	p.closing = true
	start := p.surface.offset
	p.anim = fyne.NewAnimation(160*time.Millisecond, func(v float32) {
		p.surface.offset = start + (p.surface.width-start)*v
		p.scrim.setOpacity(1 - v)
		p.surface.Refresh()
		if v >= 1 {
			p.hideNow()
		}
	})
	p.anim.Curve = fyne.AnimationEaseIn
	p.anim.Start()
}

func (p *detailPanel) hideNow() {
	if p.anim != nil {
		p.anim.Stop()
		p.anim = nil
	}
	p.closing = false
	p.restoreWorkspace()
	p.surface.Hide()
	if p.u.win != nil && p.u.win.Canvas() != nil {
		p.u.win.Canvas().Unfocus()
	}
	if p.u.resizeOverlay != nil && p.customTitlebarActive() {
		p.u.resizeOverlay.Show()
	}
	// Resume only after the sheet is actually hidden; Resume refuses to show
	// the tour while the detail surface is still visible.
	if p.u.guide != nil {
		p.u.guide.Resume()
	}
}

// customTitlebarActive reports whether the client-side title bar (and thus
// the invisible resize grips) is actually in use. The overlay must stay
// hidden on native-decorated platforms.
func (p *detailPanel) customTitlebarActive() bool {
	u := p.u
	return u.titleHost != nil && len(u.titleHost.Objects) > 0 && u.titleHost.Objects[0] == u.customTitle
}

// disableWorkspace makes covered controls inert for keyboard focus while the
// sheet is open. Mouse events are already blocked by the scrim.
func (p *detailPanel) disableWorkspace() {
	p.workspaceDisabled = p.workspaceDisabled[:0]
	p.workspacePrev = p.workspacePrev[:0]
	for _, w := range []fyne.Disableable{p.u.search, p.u.notesBtn, p.u.refreshBtn, p.u.progressBtn, p.u.queueBtn, p.u.detailBtn} {
		if w == nil {
			continue
		}
		p.workspaceDisabled = append(p.workspaceDisabled, w)
		p.workspacePrev = append(p.workspacePrev, w.Disabled())
		w.Disable()
	}
	for _, card := range p.u.cards {
		p.workspaceDisabled = append(p.workspaceDisabled, card)
		p.workspacePrev = append(p.workspacePrev, card.Disabled())
		card.Disable()
	}
}

func (p *detailPanel) restoreWorkspace() {
	var notesBtn, refreshBtn, progressBtn, queueBtn fyne.Disableable
	queueBusy := false
	if p.u != nil {
		notesBtn, refreshBtn, progressBtn, queueBtn = p.u.notesBtn, p.u.refreshBtn, p.u.progressBtn, p.u.queueBtn
		p.u.jobsMu.Lock()
		queueBusy = p.u.active != nil || len(p.u.queued) > 0
		p.u.jobsMu.Unlock()
	}
	for i, w := range p.workspaceDisabled {
		if w == nil {
			continue
		}
		// 笔记同步/刷新/同步进度 are owned by setBusy (and progress also
		// needs a selection). Re-apply their live state instead of the
		// snapshot taken when the sheet opened, or a job that finished behind
		// the sheet can leave a button stuck disabled.
		if w == notesBtn || w == refreshBtn {
			if queueBusy {
				w.Disable()
			} else {
				w.Enable()
			}
			continue
		}
		if w == progressBtn {
			if queueBusy || p.u.selected == nil {
				w.Disable()
			} else {
				w.Enable()
			}
			continue
		}
		if w == queueBtn {
			// The queue view is only meaningful while a task exists.
			if queueBusy {
				w.Enable()
			} else {
				w.Disable()
			}
			continue
		}
		if i < len(p.workspacePrev) && p.workspacePrev[i] {
			w.Disable()
		} else {
			w.Enable()
		}
	}
	// A catalog refresh while the sheet is open replaces u.cards with new
	// cards and disables them (renderCatalog). Those cards are not part of
	// the snapshot above, so re-enable everything currently mounted or the
	// grid stays inert after the sheet closes.
	for _, card := range p.u.cards {
		card.Enable()
	}
	// The catalog may have been refreshed empty while the sheet was open.
	// Recompute the detail button from the live selection instead of the
	// snapshot, or it can be enabled with nothing to open.
	if p.u.selected == nil {
		p.u.showEmptyDetail()
	} else if p.u.detailBtn != nil {
		p.u.detailBtn.Enable()
	}
	p.workspaceDisabled = nil
	p.workspacePrev = nil
}

func (p *detailPanel) setSection(section detailSection) {
	if section < detailOverview || section > detailPublic {
		section = detailOverview
	}
	p.section = section
	p.overviewBox.Hide()
	p.mineBox.Hide()
	p.publicBox.Hide()
	p.activeBox().Show()
	for i, btn := range p.segButtons {
		if detailSection(i) == section {
			btn.SetImportance(widget.HighImportance)
		} else {
			btn.SetImportance(widget.LowImportance)
		}
		btn.Refresh()
	}
	if p.dirty[section] {
		p.renderSection(section)
	}
	p.refreshScroll()
	p.scroll.ScrollToTop()
	if section == detailOverview {
		p.ensureInfo()
	}
}

// refreshScroll re-measures the scroll content after a section or async
// render changes its height; without this, long note lists keep the old
// scroll bounds and cannot reach later items.
func (p *detailPanel) refreshScroll() {
	if p.scroll != nil {
		p.scroll.Refresh()
	}
}

func (p *detailPanel) startSlide() {
	if p.anim != nil {
		p.anim.Stop()
	}
	width := p.surface.width
	if !p.u.app.Settings().ShowAnimations() {
		p.surface.offset = 0
		p.scrim.setOpacity(1)
		p.surface.Refresh()
		return
	}
	p.scrim.setOpacity(0)
	p.anim = fyne.NewAnimation(190*time.Millisecond, func(v float32) {
		p.surface.offset = width * (1 - v)
		p.scrim.setOpacity(v)
		p.surface.Refresh()
	})
	p.anim.Curve = fyne.AnimationEaseOut
	p.anim.Start()
}

func (p *detailPanel) load(gen int64, b *model.Book) {
	if b == nil {
		return
	}
	// Capture before the cache reads: a sync that lands while this load is in
	// flight bumps notesSeq, and its (newer) counts must not be overwritten by
	// this read's older snapshot.
	seq := p.u.notesSeq.Load()
	anns, annErr := p.u.svc.CachedNotes(b)
	public, pubErr := p.u.svc.CachedPublicNotes(b)
	fyne.Do(func() {
		if p.gen.Load() != gen || p.book != b || p.u.notesSeq.Load() != seq {
			return
		}
		p.anns = anns
		p.public = public
		p.cacheLoaded = true
		// Clear the previous load's error before recording this one; a
		// successful retry must not leave "我的 ?" or a stale error banner.
		p.annErr, p.publicErr = "", ""
		if annErr != nil {
			p.annErr = annErr.Error()
		}
		if pubErr != nil {
			p.publicErr = pubErr.Error()
		}
		// Keep card badges, red dots and the detail line in sync with the
		// cache just read. Books with no built files use the cache as their
		// baseline (Catalog does the same), so only built books can become
		// out of sync here.
		if b.CacheDir != "" {
			// Do not turn a failed cache read into a count of zero: that would
			// mark a correctly built book 有更新 and trigger a pointless
			// rebuild. Only a successfully read cache updates its counter.
			changed := false
			if annErr == nil {
				b.WereadNotes = len(anns)
				changed = true
			}
			if pubErr == nil {
				b.PublicNotes = len(public)
				// The 热/友 badges and their mismatch dots read the split
				// counts; they must move with the total this read just made
				// current, not wait for the next full Catalog refresh.
				b.HotNotes, b.FriendNotes = model.PublicNoteCounts(public)
				changed = true
			}
			if changed {
				if annErr == nil && pubErr == nil {
					// Both caches were read successfully, so the catalog's unknown
					// flag is stale. Clear it before repainting; leaving it set
					// would keep "?" on the card even though the detail now shows
					// real counts.
					b.NoteCountsUnknown = false
				}
				p.u.updateBookDisplay(b)
			}
		}
		p.dirty = [3]bool{true, true, true}
		p.renderSection(p.section)
		p.updateSegments()
		p.updateChips()
		// setSection already called ensureInfo synchronously when the overview
		// was opened. Calling it again here can retry a request that just
		// failed and replace its error hint with a fresh "正在加载" state.
	})
}

func (p *detailPanel) ensureInfo() {
	if p.book == nil || p.infoLoading {
		return
	}
	gen := p.gen.Load()
	if p.info != nil && service.BookInfoFresh(p.info, time.Now()) {
		return
	}
	if p.info == nil {
		p.readCachedInfo(gen)
		return
	}
	p.fetchInfo(gen)
}

// readCachedInfo keeps state-directory I/O off the Fyne main thread. Opening
// detail during a sync on a slow disk must not block the event loop.
func (p *detailPanel) readCachedInfo(gen int64) {
	p.infoLoading = true
	p.setInfoStatus("正在读取简介缓存…")
	p.renderOverview()
	book := p.book
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		cached, _ := p.u.svc.CachedBookInfo(book)
		fyne.Do(func() {
			if p.gen.Load() != gen || p.book != book {
				return
			}
			p.infoLoading = false
			if cached != nil {
				p.info = cached
				if service.BookInfoFresh(cached, time.Now()) {
					p.setInfoStatus("")
					p.renderOverview()
					return
				}
			}
			p.fetchInfo(gen)
		})
	}()
}

func (p *detailPanel) fetchInfo(gen int64) {
	if p.book == nil {
		return
	}
	if p.info != nil && service.BookInfoFresh(p.info, time.Now()) {
		return
	}
	if !p.u.svc.HasSession() {
		p.setInfoStatus("登录微信读书后可刷新简介。")
		p.renderOverview()
		return
	}
	infoGen := p.infoGen.Add(1)
	p.infoLoading = true
	p.setInfoStatus("正在加载微信读书简介…")
	p.renderOverview()
	book := p.book
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		info, err := p.u.svc.RefreshBookInfo(ctx, book)
		fyne.Do(func() {
			// Only the currently displayed fetch may clear the shared
			// loading flag; an older book's completion must not make the
			// new book look idle and trigger a duplicate request.
			if p.gen.Load() != gen || p.infoGen.Load() != infoGen {
				return
			}
			p.infoLoading = false
			if err != nil {
				if p.info == nil {
					p.setInfoStatus("简介暂不可用：" + err.Error())
				} else {
					p.setInfoStatus("简介刷新失败，显示上次缓存。")
				}
				p.renderOverview()
				return
			}
			p.info = info
			p.setInfoStatus("")
			p.renderOverview()
		})
	}()
}

func (p *detailPanel) setInfoStatus(text string) {
	p.infoStatus.SetText(text)
	if strings.TrimSpace(text) == "" {
		p.infoStatus.Hide()
	} else {
		p.infoStatus.Show()
	}
}

func (p *detailPanel) toggleIntro() {
	p.introExpanded = !p.introExpanded
	p.renderOverview()
}

func (p *detailPanel) updateHeader() {
	b := p.book
	if b == nil {
		return
	}
	p.title.SetText(b.Title)
	author := strings.TrimSpace(b.Author)
	if author == "" {
		author = "作者未知"
	}
	p.author.SetText(author)
	p.updateChips()
	p.updateSegments()
	// loadCover also resolves disk-only covers (legacy cache) for books whose
	// metadata lost the URL, so do not gate the detail cover on CoverURL.
	gen := p.gen.Load()
	p.u.loadCover(b, func(img image.Image) {
		if p.gen.Load() != gen || p.book != b {
			return
		}
		p.cover.Image = img
		p.cover.Show()
		p.coverBg.Hide()
		p.coverTxt.Hide()
		p.cover.Refresh()
	})
}

func (p *detailPanel) updateChips() {
	b := p.book
	if b == nil {
		return
	}
	dark := p.u.dark
	objs := make([]fyne.CanvasObject, 0, 3)
	if b.InWeRead {
		accent := publicAccent(dark)
		objs = append(objs, detailPill("微信读书", accent, darkTint(accent)))
	} else {
		accent := neutralAccent(dark)
		objs = append(objs, detailPill("本地", accent, darkTint(accent)))
	}
	status := b.Status
	if status == "" {
		status = "未下载"
	}
	statusColor := neutralAccent(dark)
	switch {
	case b.Stale || status == "有更新":
		// Never paint a stale rebuild request green: the card shows a red
		// update dot for the same state.
		statusColor = ownAccent(dark)
	case p.u.syncWarn[b.BookID] != "":
		// Partial public-note failure: the card shows a warning dot, so the
		// sheet must not present the book as fully synced.
		statusColor = ownAccent(dark)
	case b.Transport == model.TransportCloud && (b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryPending || b.CloudState == model.DeliveryDownloaded):
		statusColor = publicAccent(dark)
	case hasLocal(b):
		statusColor = successAccent(dark)
	}
	objs = append(objs, detailPill(status, statusColor, darkTint(statusColor)))
	// ReadingUpdated > 0 means a real 0% record exists; do not hide it as
	// "never read" just because the percentage is zero.
	if b.ReadingProgress > 0 || b.ReadingUpdated > 0 {
		objs = append(objs, detailPill(fmt.Sprintf("进度 %d%%", b.ReadingProgress), neutralAccent(dark), darkTint(neutralAccent(dark))))
	}
	if b.Format != "" {
		objs = append(objs, detailPill(strings.ToUpper(b.Format), theme.Color(theme.ColorNameForeground), theme.Color(theme.ColorNameInputBackground)))
	}
	p.chips.Objects = objs
	p.chips.Refresh()
	p.updateActions()
}

// updateActions exposes exactly the operations valid for the book's current
// state next to the detail cover: download while absent, delete once on the
// Kindle, and note sync only when the local build is behind the cloud counts.
func (p *detailPanel) updateActions() {
	b := p.book
	if b == nil || p.actions == nil {
		return
	}
	local := hasLocal(b)
	// A recorded sync warning (public pull failed) keeps the retry action
	// available even when all counters happen to match.
	// Share the card/queue predicate so a pending Kindle clipping (NewNotes)
	// exposes the same 同步 action as the cover's update dot.
	// Unknown counts also need the explicit sync action: forceUpdate re-reads
	// the cache and can repair a corrupt/locked one, and without this button
	// an unreadable cache leaves the book with no recovery path in the UI.
	mismatch := needsUpdate(b) || p.u.syncWarn[b.BookID] != "" || !noteCountsKnown(b)
	p.downloadBtn.Hide()
	p.syncBtn.Hide()
	p.deleteBtn.Hide()
	p.cancelBtn.Hide()
	if p.u.bookJobBusy(b.BookID) {
		// A running/queued job owns the row: only cancellation is valid.
		// DeleteKindle has no cancellable context, so show a disabled label
		// instead of a button that would only pretend to stop it.
		if p.u.activeJobTarget(b.BookID) == "delete-kindle" {
			p.cancelBtn.SetText("删除中")
			p.cancelBtn.btn.Disable()
		} else {
			p.cancelBtn.SetText("取消")
			p.cancelBtn.btn.Enable()
		}
		p.cancelBtn.Show()
		p.actions.Refresh()
		// The previously focused action is now hidden; move focus to the
		// section button instead of leaving a dead focus target.
		p.refocusHiddenAction()
		return
	}
	busy := p.u.syncPending(b.BookID)
	if !local {
		p.downloadBtn.SetText("下载")
		if b.CloudState == model.DeliverySent {
			p.downloadBtn.SetText("覆盖下载")
		}
		p.downloadBtn.Show()
		p.downloadBtn.btn.Enable()
		if busy || p.u.isPending(b.BookID, "download-book") || p.u.isPending(b.BookID, "download-book-force") {
			p.downloadBtn.btn.Disable()
		}
	} else {
		p.deleteBtn.Show()
		p.deleteBtn.btn.Enable()
		if mismatch {
			p.syncBtn.Show()
			p.syncBtn.btn.Enable()
		}
		if busy {
			p.deleteBtn.btn.Disable()
			p.syncBtn.btn.Disable()
		}
	}
	p.actions.Refresh()
	// Do not leave keyboard focus on a button that just disappeared after a
	// state transition; Enter must never activate a hidden action.
	p.refocusHiddenAction()
}

// refocusHiddenAction moves focus off any action button hidden by the latest
// state transition. All four action buttons are checked in one place so a new
// button cannot be forgotten in one branch.
func (p *detailPanel) refocusHiddenAction() {
	if p.u == nil || p.u.win == nil || p.u.win.Canvas() == nil {
		return
	}
	focused := p.u.win.Canvas().Focused()
	for _, action := range []*detailFocusButton{p.downloadBtn, p.syncBtn, p.deleteBtn, p.cancelBtn} {
		if focused == action && !action.Visible() {
			p.u.win.Canvas().Focus(p.segButtons[p.section])
			return
		}
	}
}

func (p *detailPanel) updateSegments() {
	// The sheet renders synchronously while the local cache read is still in
	// flight; do not assert "我的 0 / 书友 0" before those numbers are known.
	// Any already-known rows win, so incremental updates keep showing counts.
	mine := fmt.Sprintf("我的 %d", len(p.anns))
	if !p.cacheLoaded && len(p.anns) == 0 {
		mine = "我的 …"
	}
	if p.annErr != "" {
		mine = "我的 ?"
	}
	public := fmt.Sprintf("书友 %d", len(p.public))
	if !p.cacheLoaded && len(p.public) == 0 {
		public = "书友 …"
	}
	if p.publicErr != "" {
		public = "书友 ?"
	}
	texts := []string{"概览", mine, public}
	for i, btn := range p.segButtons {
		btn.SetText(texts[i])
	}
}

func (p *detailPanel) renderOverview() {
	defer p.refreshScroll()
	if p.book == nil {
		return
	}
	if p.book.CacheDir == "" && p.book.EPUBPath == "" {
		p.downloadHint.Show()
	} else {
		p.downloadHint.Hide()
	}
	info := p.info
	if info == nil {
		p.rating.SetText("")
		p.rating.Hide()
		p.meta.SetText("")
		p.meta.Hide()
		// Only an actual completion may show "暂无简介"; while the request
		// is in flight the same line must not contradict the status label.
		// A failed/no-session load has no data, so say "尚未获取" rather than
		// claiming the book has no intro.
		if p.infoLoading || p.infoStatus.Text == "" {
			p.intro.SetText("正在加载微信读书简介…")
		} else {
			p.intro.SetText("简介尚未获取")
		}
		p.introBtn.Hide()
	} else {
		if info.Rating > 0 {
			label := fmt.Sprintf("推荐值 %.1f%%", info.Rating)
			if info.RatingCount > 0 {
				label += fmt.Sprintf(" · %s人评分", formatCN(info.RatingCount))
			}
			p.rating.SetText(label)
			p.rating.Show()
		} else {
			p.rating.SetText("")
			p.rating.Hide()
		}
		var meta []string
		if info.Category != "" {
			meta = append(meta, info.Category)
		}
		if info.Publisher != "" {
			meta = append(meta, info.Publisher)
		}
		if info.PublishTime != "" {
			meta = append(meta, info.PublishTime)
		}
		if info.WordCount > 0 {
			meta = append(meta, formatCN(info.WordCount)+"字")
		}
		p.meta.SetText(strings.Join(meta, " · "))
		if len(meta) == 0 {
			p.meta.Hide()
		} else {
			p.meta.Show()
		}
		text := strings.TrimSpace(info.Intro)
		if text == "" {
			// A fetched-but-empty intro is indistinguishable from a partial
			// sync; say so instead of a bare "暂无简介" the user cannot explain.
			p.intro.SetText("暂无简介（内容可能仍在同步或尚未下载完成）")
			p.introBtn.Hide()
		} else if !p.introExpanded && len([]rune(text)) > 160 {
			p.intro.SetText(truncateRunes(text, 160) + "…")
			p.introBtn.SetText("展开全文")
			p.introBtn.Show()
		} else {
			p.intro.SetText(text)
			p.introBtn.SetText("收起")
			p.introBtn.Show()
			if len([]rune(text)) <= 160 {
				p.introBtn.Hide()
			}
		}
	}
	pubHi, pubThought, pubReview := publicCounts(p.public)
	social := fmt.Sprintf("热门划线 %d · 想法 %d · 书评 %d", pubHi, pubThought, pubReview)
	switch {
	case !p.cacheLoaded:
		// Do not present a pre-load zero as if the book had no public content.
		social = "正在读取书友公开内容…"
	case p.publicErr != "":
		social += "（部分书友内容读取失败，详见“书友”页）"
	case pubHi == 0 && pubThought == 0 && pubReview == 0:
		// The toolbar's 笔记同步 plan skips books whose counts are all zero,
		// so do not promise it will fetch this book.
		social += "（书友内容可能尚未同步完整）"
	}
	p.social.SetText(social)
	p.overviewBox.Refresh()
	p.refreshScroll()
}

const detailPageSize = 40

type publicGroup struct {
	rows  []model.Annotation
	box   *fyne.Container
	shown int
}

// appendMinePage adds only the next page of notes. Chapters carried over from
// the previous page keep their heading, so load-more does not rebuild cards
// that are already on screen.
func (p *detailPanel) appendMinePage(start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(p.anns) {
		end = len(p.anns)
	}
	for i := start; i < end; i++ {
		a := p.anns[i]
		chapter := strings.TrimSpace(a.ChapterTitle)
		if chapter == "" {
			chapter = "未分章"
		}
		if chapter != p.mineLastChapter {
			p.mineLastChapter = chapter
			p.mineBox.Add(detailHeading(chapter, theme.Color(theme.ColorNamePrimary)))
		}
		p.mineBox.Add(p.noteCard(a.Text, a.Note, mineMeta(a), ownAccent(p.u.dark), "批注：", "", 0, 0, func() { p.confirmDeleteMineNote(a) }))
	}
	p.mineShown = end
}

func (p *detailPanel) addMineMore() {
	p.mineMore = nil
	if p.mineShown >= len(p.anns) {
		return
	}
	label := fmt.Sprintf("加载更多（已显示 %d / %d）", p.mineShown, len(p.anns))
	btn := widget.NewButton(label, func() {
		if p.mineMore != nil {
			p.mineBox.Remove(p.mineMore)
		}
		start := p.mineShown
		p.mineLimit = start + detailPageSize
		end := p.mineLimit
		if end > len(p.anns) {
			end = len(p.anns)
		}
		p.appendMinePage(start, end)
		p.addMineMore()
		p.mineBox.Refresh()
		p.refreshScroll()
	})
	btn.Importance = widget.LowImportance
	// Store the wrapper that is actually added: Container.Remove matches direct
	// children, so keeping the raw button would never remove the old control.
	p.mineMore = container.NewCenter(btn)
	p.mineBox.Add(p.mineMore)
}

func (p *detailPanel) appendPublicPage(target int) {
	// Round-robin across groups so a large 热门划线 section cannot consume
	// the whole page and leave the 想法/书评 headings with empty boxes.
	for p.publicShown < target {
		added := false
		for gi := range p.publicGroups {
			if p.publicShown >= target {
				break
			}
			g := &p.publicGroups[gi]
			if g.shown >= len(g.rows) {
				continue
			}
			a := g.rows[g.shown]
			g.box.Add(p.noteCard(a.Text, a.Note, publicMeta(a), publicAccent(p.u.dark), "内容：", a.Author, a.Likes, a.Users, nil))
			g.shown++
			p.publicShown++
			added = true
		}
		if !added {
			break
		}
	}
}

func (p *detailPanel) addPublicMore() {
	p.publicMore = nil
	if p.publicShown >= len(p.public) {
		return
	}
	label := fmt.Sprintf("加载更多（已显示 %d / %d）", p.publicShown, len(p.public))
	btn := widget.NewButton(label, func() {
		if p.publicMore != nil {
			p.publicBox.Remove(p.publicMore)
		}
		p.publicLimit = p.publicShown + detailPageSize
		p.appendPublicPage(p.publicLimit)
		p.addPublicMore()
		p.publicBox.Refresh()
		p.refreshScroll()
	})
	btn.Importance = widget.LowImportance
	// Store the wrapper that is actually added: Container.Remove matches direct
	// children, so keeping the raw button would never remove the old control.
	p.publicMore = container.NewCenter(btn)
	p.publicBox.Add(p.publicMore)
}

func (p *detailPanel) renderMine() {
	defer p.refreshScroll()
	p.mineBox.Objects = p.mineBox.Objects[:0]
	if len(p.anns) == 0 {
		if !p.cacheLoaded {
			p.mineBox.Add(detailEmpty("正在读取本地笔记…"))
			p.mineBox.Refresh()
			p.refreshScroll()
			return
		}
		msg := "还没有我的微信读书笔记。"
		if p.annErr != "" {
			msg = "读取微信读书笔记失败：" + p.annErr
			p.mineBox.Add(detailError(msg))
			p.mineBox.Refresh()
			return
		}
		if !p.u.svc.HasSession() {
			msg = "登录微信读书后，可在工具栏“笔记同步”里拉取我的笔记。"
		} else {
			msg += "关闭详情后，可用工具栏“笔记同步”从微信读书拉取。"
		}
		p.mineBox.Add(detailEmpty(msg))
		p.mineBox.Refresh()
		return
	}
	limit := p.mineLimit
	if limit <= 0 || limit > len(p.anns) {
		limit = len(p.anns)
	}
	p.mineShown = 0
	p.mineLastChapter = ""
	p.mineMore = nil
	p.appendMinePage(0, limit)
	if p.annErr != "" {
		p.mineBox.Add(detailError("微信读书笔记读取失败：" + p.annErr))
	}
	p.addMineMore()
	p.mineBox.Refresh()
	p.refreshScroll()
}

func (p *detailPanel) renderPublic() {
	defer p.refreshScroll()
	p.publicBox.Objects = p.publicBox.Objects[:0]
	if len(p.public) == 0 {
		if !p.cacheLoaded {
			p.publicBox.Add(detailEmpty("正在读取书友公开内容…"))
			p.publicBox.Refresh()
			return
		}
		msg := "还没有书友公开内容。关闭详情后，可用工具栏“笔记同步”拉取热门划线、书评与想法。"
		if p.publicErr != "" {
			msg = "读取书友内容失败：" + p.publicErr
			p.publicBox.Add(detailError(msg))
			p.publicBox.Refresh()
			return
		}
		p.publicBox.Add(detailEmpty(msg))
		p.publicBox.Refresh()
		return
	}
	note := widget.NewLabel("公开内容 · 只读 · 来自微信读书")
	note.SizeName = theme.SizeNameCaptionText
	p.publicBox.Add(note)
	p.publicGroups = p.publicGroups[:0]
	p.publicShown = 0
	p.publicMore = nil
	for _, group := range []struct{ kind, label string }{
		{"bestbookmark", "热门划线"},
		{"thought", "书友想法"},
		{"review", "书友书评"},
	} {
		var rows []model.Annotation
		for _, a := range p.public {
			if publicKind(a) == group.kind {
				rows = append(rows, a)
			}
		}
		if len(rows) == 0 {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if group.kind == "bestbookmark" {
				return rows[i].Users > rows[j].Users
			}
			return rows[i].Likes > rows[j].Likes
		})
		p.publicBox.Add(detailHeading(fmt.Sprintf("%s · %d", group.label, len(rows)), publicAccent(p.u.dark)))
		box := container.NewVBox()
		p.publicBox.Add(box)
		p.publicGroups = append(p.publicGroups, publicGroup{rows: rows, box: box})
	}
	target := p.publicLimit
	if target <= 0 {
		target = detailPageSize
	}
	p.appendPublicPage(target)
	if p.publicErr != "" {
		p.publicBox.Add(detailError("部分书友内容读取失败：" + p.publicErr))
	}
	p.addPublicMore()
	p.publicBox.Refresh()
	p.refreshScroll()
}

// confirmDeleteMineNote records a local tombstone. The next note pull removes
// the matching cloud highlight/thought, then filters the tombstoned key so it
// cannot reappear in the EPUB.
func (p *detailPanel) confirmDeleteMineNote(a model.Annotation) {
	if p.book == nil || a.Key == "" {
		return
	}
	book := p.book
	confirmChoices("删除笔记",
		"请选择删除范围：\n仅本地：云端保留，之后重新同步也不会拉回本地。\n本地和云端：下次笔记同步时删除云端划线/批注。",
		[]dialogChoice{
			{label: "取消", value: 0},
			{label: "仅删除本地", value: 1},
			{label: "本地和云端都删除", value: 2},
		},
		func(choice int) {
			if choice == 0 {
				return
			}
			syncCloud := choice == 2
			if err := p.u.svc.DeleteLocalNote(book.BookID, a.Key, syncCloud); err != nil {
				showErrorDialog(fmt.Errorf("删除笔记失败：%w", err), p.u.win)
				return
			}
			// Invalidate any cache load already in flight; its stale snapshot
			// still contains the note we just deleted.
			p.u.notesSeq.Add(1)
			kept := p.anns[:0]
			for _, x := range p.anns {
				if x.Key != a.Key {
					kept = append(kept, x)
				}
			}
			p.anns = kept
			p.mineLimit = detailPageSize
			p.renderMine()
			p.updateSegments()
			if b := p.u.bookByID(book.BookID); b != nil {
				// Keep the live card/badge count in step with the cache the
				// sheet just rendered; otherwise the sheet says 我的 11 while
				// the card still says 我12 until the next catalog scan.
				b.WereadNotes = len(p.anns)
				b.Stale = true
				p.u.repaintBook(b)
			}
		}, p.u.win)
}

func (p *detailPanel) noteCard(quote, note, meta string, accent color.Color, noteLabel, author string, likes, users int, onDelete func()) fyne.CanvasObject {
	bg := canvas.NewRectangle(p.cardBg)
	bg.CornerRadius = 8
	bg.StrokeColor = p.line
	bg.StrokeWidth = 1
	bar := canvas.NewRectangle(accent)
	bar.SetMinSize(fyne.NewSize(3, 1))
	body := container.NewVBox()
	if strings.TrimSpace(author) != "" {
		head := container.NewHBox(detailAvatar(author, accent), widget.NewLabelWithStyle(author, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		if likes > 0 {
			head.Add(detailPill(fmt.Sprintf("%d 赞", likes), theme.Color(theme.ColorNameForeground), theme.Color(theme.ColorNameInputBackground)))
		}
		body.Add(head)
	}
	if strings.TrimSpace(quote) != "" {
		q := widget.NewLabel(quote)
		q.Wrapping = fyne.TextWrapWord
		body.Add(q)
	}
	if strings.TrimSpace(note) != "" {
		n := widget.NewLabel(noteLabel + note)
		n.Wrapping = fyne.TextWrapWord
		body.Add(n)
	}
	if strings.TrimSpace(meta) != "" {
		m := widget.NewLabel(meta)
		m.Wrapping = fyne.TextWrapWord
		m.SizeName = theme.SizeNameCaptionText
		body.Add(m)
	}
	if users > 0 {
		body.Add(detailPill(fmt.Sprintf("%d 人划线", users), publicAccent(p.u.dark), darkTint(publicAccent(p.u.dark))))
	}
	if onDelete != nil {
		del := widget.NewButtonWithIcon("", theme.DeleteIcon(), onDelete)
		del.Importance = widget.LowImportance
		body.Add(container.NewHBox(layout.NewSpacer(), del))
	}
	content := container.NewBorder(nil, nil, bar, nil,
		container.New(layout.NewCustomPaddedLayout(12, 12, 12, 12), body))
	return container.NewStack(bg, content)
}

func (p *detailPanel) applyTheme() {
	if p == nil {
		return
	}
	dark := p.u.dark
	if dark {
		p.bg.FillColor = hex("#0f172a")
		p.cardBg = hex("#1e293b")
		p.line = hex("#334155")
		p.coverBg.FillColor = hex("#1e3a8a")
		p.coverTxt.Color = color.White
		p.scrim.setColor(color.NRGBA{R: 2, G: 6, B: 23, A: 150})
	} else {
		p.bg.FillColor = hex("#ffffff")
		p.cardBg = hex("#ffffff")
		p.line = hex("#e5e7eb")
		p.coverBg.FillColor = hex("#dbeafe")
		p.coverTxt.Color = hex("#1e3a8a")
		p.scrim.setColor(color.NRGBA{R: 15, G: 23, B: 42, A: 80})
	}
	p.bg.Refresh()
	p.coverBg.Refresh()
	p.coverTxt.Refresh()
	if p.book != nil && p.visible {
		// Re-render only the section on screen; mark the other two dirty and
		// rebuild them on activation.
		p.updateChips()
		p.dirty = [3]bool{true, true, true}
		p.renderSection(p.section)
	}
}

func detailPanelWidth(canvasWidth float32) float32 {
	if canvasWidth <= 0 {
		return 500
	}
	// Cap at 500px so a four-column slice of the 148px grid stays fully
	// visible at the default 1180px window. Below the breakpoint, use the
	// available width minus a small gutter.
	w := canvasWidth * 0.66
	if w > 500 {
		w = 500
	}
	if w < 460 {
		w = 460
	}
	if w > canvasWidth-16 {
		w = canvasWidth - 16
	}
	if w < 280 {
		return canvasWidth
	}
	return w
}

func detailHeading(text string, accent color.Color) fyne.CanvasObject {
	bar := canvas.NewRectangle(accent)
	l := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	l.Truncation = fyne.TextTruncateEllipsis
	// A Label with ellipsis truncation reports the ellipsis as its minimum
	// width. An HBox therefore allocates only "…" and the heading vanishes.
	// Border gives the label the remaining row width, so it truncates only
	// when the chapter title is actually too long.
	// Border gives the row the full label height (14px text has ~34px with the
	// widget's inner padding); centering the 14px accent keeps it on the text
	// line instead of floating 8px above the first glyph.
	return container.NewBorder(nil, nil,
		container.NewCenter(container.NewGridWrap(fyne.NewSize(3, 14), bar)), nil, l)
}

func detailPill(text string, fg, bg color.Color) fyne.CanvasObject {
	r := canvas.NewRectangle(bg)
	r.CornerRadius = 10
	t := canvas.NewText(text, fg)
	t.TextSize = 11
	t.Alignment = fyne.TextAlignCenter
	size := fyne.MeasureText(text, 11, fyne.TextStyle{Bold: true})
	r.SetMinSize(fyne.NewSize(size.Width+16, 22))
	return container.NewStack(r, container.NewCenter(t))
}

func detailAvatar(name string, fill color.Color) fyne.CanvasObject {
	initial := "友"
	if runes := []rune(strings.TrimSpace(name)); len(runes) > 0 {
		initial = string(runes[0])
	}
	circle := canvas.NewCircle(fill)
	// Dark ink on light accents, light ink on dark accents.
	t := canvas.NewText(initial, theme.Color(theme.ColorNameForegroundOnPrimary))
	t.TextSize = 11
	t.Alignment = fyne.TextAlignCenter
	// HBox stretches children to the author-label height (~34px); a bare
	// GridWrap would pin the 24px avatar to the top instead of the text axis.
	return container.NewCenter(
		container.NewGridWrap(fyne.NewSize(24, 24), container.NewStack(circle, container.NewCenter(t))))
}

func detailEmpty(text string) fyne.CanvasObject {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	return container.New(layout.NewCustomPaddedLayout(10, 10, 12, 12), l)
}

func detailError(text string) fyne.CanvasObject {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	l.TextStyle = fyne.TextStyle{Italic: true}
	l.Importance = widget.DangerImportance
	return container.New(layout.NewCustomPaddedLayout(10, 10, 12, 12), l)
}

func mineMeta(a model.Annotation) string {
	parts := []string{"微信读书 · 我的"}
	if a.ChapterTitle != "" {
		parts = append(parts, a.ChapterTitle)
	}
	if a.Range != "" {
		parts = append(parts, a.Range)
	}
	return strings.Join(parts, " · ")
}

func publicMeta(a model.Annotation) string {
	parts := []string{"书友"}
	if a.ChapterTitle != "" {
		parts = append(parts, a.ChapterTitle)
	}
	return strings.Join(parts, " · ")
}

func publicKind(a model.Annotation) string {
	if a.SourceKind != "" {
		return a.SourceKind
	}
	switch a.Kind {
	case "highlight":
		return "bestbookmark"
	case "review":
		return "review"
	default:
		return "thought"
	}
}

func publicCounts(anns []model.Annotation) (hi, thought, review int) {
	for _, a := range anns {
		switch publicKind(a) {
		case "bestbookmark":
			hi++
		case "review":
			review++
		default:
			thought++
		}
	}
	return
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n])
}

func formatCN(n int) string {
	if n < 10000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1f万", float64(n)/10000)
}

func darkTint(c color.Color) color.Color {
	r, g, b, _ := c.RGBA()
	return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 38}
}

// detailScrim dims the application content and closes the sheet when tapped.
type detailScrim struct {
	widget.BaseWidget
	fill  *canvas.Rectangle
	base  color.NRGBA
	onTap func()
	guard func() bool
}

func newDetailScrim(onTap func()) *detailScrim {
	s := &detailScrim{
		fill:  canvas.NewRectangle(color.NRGBA{R: 2, G: 6, B: 23, A: 150}),
		base:  color.NRGBA{R: 2, G: 6, B: 23, A: 150},
		onTap: onTap,
	}
	s.ExtendBaseWidget(s)
	return s
}

func (s *detailScrim) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(s.fill) }

func (s *detailScrim) setColor(c color.Color) {
	s.base = color.NRGBAModel.Convert(c).(color.NRGBA)
	s.setOpacity(1)
}

// setOpacity scales the themed scrim alpha so open can fade it in.
func (s *detailScrim) setOpacity(ratio float32) {
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	c := s.base
	c.A = uint8(float32(s.base.A) * ratio)
	s.fill.FillColor = c
	s.fill.Refresh()
}

func (s *detailScrim) Tapped(*fyne.PointEvent) {
	if s.guard != nil && s.guard() {
		return
	}
	if s.onTap != nil {
		s.onTap()
	}
}

// Scrolled consumes wheel/trackpad input over the dimmed workspace.
func (s *detailScrim) Scrolled(*fyne.ScrollEvent) {}

// detailSheet consumes taps inside the sheet so they cannot reach the scrim.
type detailSheet struct {
	widget.BaseWidget
	content fyne.CanvasObject
	panel   *detailPanel
}

func (s *detailSheet) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(s.content)
}

// Tapped fires for clicks on non-focusable sheet content. Fyne unfocuses on
// such clicks, which would let Shift+Tab reach the window controls; restore
// the ring to the active section.
func (s *detailSheet) Tapped(*fyne.PointEvent) {
	if s.panel != nil && s.panel.visible {
		s.panel.focusActive()
	}
}

// detailSurface lays the scrim and the sliding sheet inside the content stack
// below the titlebar. The sheet is a layout input, not a raw Move animation.
type detailSurface struct {
	widget.BaseWidget
	panel  *detailPanel
	scrim  *detailScrim
	sheet  *detailSheet
	width  float32
	offset float32
	left   bool
}

func (s *detailSurface) CreateRenderer() fyne.WidgetRenderer {
	return &detailSurfaceRenderer{surface: s, objects: []fyne.CanvasObject{s.scrim, s.sheet}}
}

func (s *detailSurface) MinSize() fyne.Size { return fyne.NewSize(0, 0) }

type detailSurfaceRenderer struct {
	surface *detailSurface
	objects []fyne.CanvasObject
}

func (r *detailSurfaceRenderer) Layout(size fyne.Size) {
	r.surface.scrim.Move(fyne.NewPos(0, 0))
	r.surface.scrim.Resize(size)
	// Recompute from the live surface width so the sheet follows window
	// resizes while it is open, instead of freezing the width from open time.
	w := detailPanelWidth(size.Width)
	if w > size.Width {
		w = size.Width
	}
	if w < 0 {
		w = 0
	}
	r.surface.width = w
	x := size.Width - w + r.surface.offset
	if r.surface.left {
		x = -r.surface.offset
	}
	r.surface.sheet.Move(fyne.NewPos(x, 0))
	r.surface.sheet.Resize(fyne.NewSize(w, size.Height))
}

func (r *detailSurfaceRenderer) MinSize() fyne.Size           { return fyne.NewSize(0, 0) }
func (r *detailSurfaceRenderer) Refresh()                     { r.Layout(r.surface.Size()) }
func (r *detailSurfaceRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *detailSurfaceRenderer) Destroy()                     {}

func (u *ui) installDetailShortcuts() {
	if u.win == nil || u.win.Canvas() == nil {
		return
	}
	// Fyne only turns a CustomShortcut into a shortcut when a modifier is
	// present, so an unmodified Escape must go through a focused widget or
	// the canvas fallback. The fallback stays for the no-focus case.
	u.win.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		// Canvas dialogs own Escape while they are open.
		if u.win.Canvas().Overlays().Top() != nil {
			return
		}
		if u.loginOverlay != nil && u.loginOverlay.Visible() {
			if ev.Name == fyne.KeyEscape {
				u.cancelLogin()
			}
			return
		}
		if u.detail != nil && u.detail.handleKey(ev) {
			return
		}
		u.handleCatalogKey(ev)
	})
}

// handleKey is shared by the focused sheet controls and the canvas fallback.
func (p *detailPanel) handleKey(ev *fyne.KeyEvent) bool {
	if ev == nil || !p.visible {
		return false
	}
	// A modal dialog (delete confirmation, queue, cloud auth) lives in the
	// canvas overlay stack. Without this check Esc/arrows reached the sheet
	// underneath it and hid/navigated the dossier behind the still-open dialog.
	if p.u != nil && p.u.win != nil && p.u.win.Canvas() != nil &&
		p.u.win.Canvas().Overlays().Top() != nil {
		return false
	}
	switch ev.Name {
	case fyne.KeyEscape:
		p.hide()
		return true
	case fyne.KeyUp:
		p.scrollBy(-48)
		return true
	case fyne.KeyDown:
		p.scrollBy(48)
		return true
	case fyne.KeyPageUp:
		p.scrollBy(-p.pageStep())
		return true
	case fyne.KeyPageDown:
		p.scrollBy(p.pageStep())
		return true
	case fyne.KeyTab:
		p.focusNext()
		return true
	}
	return false
}

// focusNext cycles focus through the sheet's own controls. Wrapping here is
// what makes the sheet modal for keyboard users: focus never reaches the
// toolbar or title bar behind the scrim.
func (p *detailPanel) focusNext() { p.focusStep(1) }

func (p *detailPanel) focusPrev() { p.focusStep(-1) }

func (p *detailPanel) focusStep(delta int) {
	if p.u == nil || p.u.win == nil || p.u.win.Canvas() == nil {
		return
	}
	canvas := p.u.win.Canvas()
	ring := make([]fyne.Focusable, 0, 6)
	if p.closeBtn != nil && p.closeBtn.Visible() {
		ring = append(ring, p.closeBtn)
	}
	for i := range p.segButtons {
		if p.segButtons[i] != nil && p.segButtons[i].Visible() {
			ring = append(ring, p.segButtons[i])
		}
	}
	for _, action := range []*detailFocusButton{p.downloadBtn, p.syncBtn, p.deleteBtn, p.cancelBtn} {
		if action != nil && action.Visible() {
			ring = append(ring, action)
		}
	}
	// introBtn keeps Visible()==true when its overview box is hidden.
	if p.section == detailOverview && p.introBtn != nil && p.introBtn.Visible() {
		ring = append(ring, p.introBtn)
	}
	if len(ring) == 0 {
		return
	}
	next := 0
	if delta < 0 {
		next = len(ring) - 1
	}
	if focused := canvas.Focused(); focused != nil {
		for i, item := range ring {
			if item == focused {
				next = (i + delta + len(ring)) % len(ring)
				break
			}
		}
	}
	// Skip targets Fyne cannot focus (hidden ancestor); otherwise a single
	// dead entry would pin Tab on the previous button forever.
	for i := 0; i < len(ring); i++ {
		item := ring[(next+i*delta+len(ring)*len(ring))%(len(ring))]
		canvas.Focus(item)
		if canvas.Focused() == item {
			return
		}
	}
}

// focusActive restores focus to the current section button after a click
// cleared it. Keeping the focus non-nil preserves Escape and the focus ring.
func (p *detailPanel) focusActive() {
	if p.u == nil || p.u.win == nil || p.u.win.Canvas() == nil {
		return
	}
	if p.section < detailOverview || p.section > detailPublic {
		return
	}
	p.u.win.Canvas().Focus(p.segButtons[p.section])
}

func (p *detailPanel) pageStep() float32 {
	if p.scroll == nil {
		return 320
	}
	step := p.scroll.Size().Height * 0.85
	if step < 120 {
		step = 320
	}
	return step
}

func (p *detailPanel) scrollBy(dy float32) {
	if p.scroll == nil {
		return
	}
	maxY := p.scroll.Content.MinSize().Height - p.scroll.Size().Height
	if maxY < 0 {
		maxY = 0
	}
	y := p.scroll.Offset.Y + dy
	if y < 0 {
		y = 0
	} else if y > maxY {
		y = maxY
	}
	p.scroll.ScrollToOffset(fyne.NewPos(p.scroll.Offset.X, y))
}

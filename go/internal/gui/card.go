package gui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// bookCard is a tappable cover card used by the catalog grid. It mirrors the
// Python card: cover, two-line title, KOReader/Kindle/notes actions.
type bookCard struct {
	widget.BaseWidget
	ui                *ui
	book              *model.Book
	cover             *canvas.Image
	coverBg           *canvas.Rectangle
	coverText         *canvas.Text
	coverTitle        *canvas.Text
	placeholder       fyne.CanvasObject
	dot               *dotButton
	download          *coverActionBadge
	remove            *coverActionBadge
	coverBox          *coverBadgeBox
	bg                *canvas.Rectangle
	title             *widget.Label
	friendCount       *countBadge
	mineCount         *countBadge
	actions           *fyne.Container
	tip               hoverTip
	content           fyne.CanvasObject
	selected          bool
	focused           bool
	lastTap           time.Time
	lastTapPos        fyne.Position
	tapWindowOverride time.Duration
	lastAction        time.Time
	lastActionKind    string
	disabled          bool
	editMode          bool

	pressTimer  *time.Timer
	pressing    bool
	pressFired  bool
	suppressTap bool
	pressStart  fyne.Position
}

func newBookCard(u *ui, b *model.Book) *bookCard {
	c := &bookCard{ui: u, book: b}
	tip := u.tooltipManager()
	c.tip.bind(tip, cardHoverText(b))
	c.bg = canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	c.bg.CornerRadius = 8
	c.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	c.bg.StrokeWidth = 1

	c.cover = canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	c.cover.FillMode = canvas.ImageFillContain
	c.cover.SetMinSize(fyne.NewSize(112, 150))
	c.cover.CornerRadius = 4
	c.cover.Hide()
	c.coverBg = canvas.NewRectangle(hex("#1e3a8a"))
	c.coverBg.SetMinSize(fyne.NewSize(112, 150))
	c.coverBg.CornerRadius = 4
	c.coverText = canvas.NewText("书", color.White)
	c.coverText.TextSize = 30
	c.coverText.Alignment = fyne.TextAlignCenter
	c.coverTitle = canvas.NewText(shortCardTitle(b.Title), theme.Color(theme.ColorNameDisabled))
	c.coverTitle.TextSize = 10
	c.coverTitle.Alignment = fyne.TextAlignCenter
	placeholderText := container.NewVBox(
		container.NewCenter(c.coverText),
		container.NewCenter(c.coverTitle),
	)
	c.placeholder = container.NewStack(c.coverBg, container.NewCenter(placeholderText))
	dotBtn := newDotButton(hex("#2563eb"), func() {
		c.cancelPendingTap()
		if c.allowAction("update") {
			u.forceUpdate(b)
		}
	})
	dotBtn.a11y = "有更新，同步《" + b.Title + "》"
	dotBtn.tip.bind(tip, updateDotHoverText())
	c.dot = dotBtn
	if !needsUpdate(b) {
		c.dot.Hide()
	}
	// The sync badge sits in the same inside-corner slot as download/delete.
	c.download = newCoverActionBadge("↓", hex("#0f766e"), func() {
		c.cancelPendingTap()
		if c.allowAction("kindle") {
			u.toggleKindle(b)
		}
	})
	c.download.a11y = "下载《" + b.Title + "》并推送到 Kindle"
	c.download.tip.bind(tip, "下载并推送到 Kindle")
	c.remove = newCoverActionBadge("−", hex("#dc2626"), func() {
		c.cancelPendingTap()
		if c.allowAction("delete") {
			u.confirmDeleteKindle(b)
		}
	})
	c.remove.a11y = "删除《" + b.Title + "》的本地 AZW3"
	c.remove.tip.bind(tip, "删除本地 AZW3（含 Kindle 文件与 .sdr）")
	c.remove.Hide()
	c.coverBox = newCoverBadgeBox(container.NewStack(c.placeholder, c.cover), c.dot, c.download, c.remove)
	coverBox := c.coverBox

	c.title = widget.NewLabel(cardTitle(b.Title))
	c.title.Alignment = fyne.TextAlignCenter
	// Card titles are already measured into at most two lines. Disable Fyne's
	// extra wrapping so a long CJK title cannot grow to a third line and push
	// the action row out of the card.
	c.title.Wrapping = fyne.TextWrapOff
	titleBox := container.NewCenter(container.NewGridWrap(fyne.NewSize(130, 42), c.title))

	publicColor := publicAccent(u.dark)
	mineColor := ownAccent(u.dark)
	c.friendCount = newCountBadge("friend", publicColor, badgeCount("友", b.PublicNotes), func() {
		c.cancelPendingTap()
		u.showBookDetail(b, detailPublic)
	})
	c.friendCount.tip.bind(tip, friendHoverText(b))
	c.mineCount = newCountBadge("own", mineColor, badgeCount("我", b.WereadNotes), func() {
		c.cancelPendingTap()
		u.showBookDetail(b, detailMine)
	})
	c.mineCount.tip.bind(tip, mineHoverText(b))
	// Center the action row under the centered cover and title; a bare HBox
	// would hug the card's left edge on wider cells.
	c.actions = container.NewHBox(c.friendCount, c.mineCount)
	actions := container.NewCenter(c.actions)
	// Explicit spacers give the cover breathing room from the top border and
	// keep the count grid separated from the two-line title.
	inner := container.New(
		layout.NewCustomPaddedVBoxLayout(0),
		cardSpacer(6), coverBox, cardSpacer(8), titleBox, cardSpacer(6), actions, cardSpacer(6),
	)
	c.content = container.NewStack(c.bg, container.NewPadded(inner))
	c.ExtendBaseWidget(c)
	c.refreshCounts()
	c.applyTheme()
	c.setEditMode(u.editMode)
	return c
}

const (
	cardCoverWidth  = 112
	cardCoverHeight = 150
)

// coverBadgeBox is the cover plus its top-right state badges. The update dot's
// center is pinned to the cover's top-right corner; the download/delete
// badges sit inside the cover corner like an iOS edit badge. A small extra
// band above the cover keeps the outside half of the update dot clickable.
type coverBadgeBox struct {
	widget.BaseWidget
	content  *fyne.Container
	cover    fyne.CanvasObject
	dot      fyne.CanvasObject
	download fyne.CanvasObject
	remove   fyne.CanvasObject
	jiggle   float32
	imageW   float32
	imageH   float32
}

func newCoverBadgeBox(cover, dot, download, remove fyne.CanvasObject) *coverBadgeBox {
	b := &coverBadgeBox{cover: cover, dot: dot, download: download, remove: remove}
	b.content = container.NewWithoutLayout(cover, dot, download, remove)
	b.content.Layout = &coverBadgeLayout{box: b}
	b.ExtendBaseWidget(b)
	return b
}

func (b *coverBadgeBox) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(b.content)
}

func (b *coverBadgeBox) setJiggle(dx float32) {
	if b.jiggle == dx {
		return
	}
	b.jiggle = dx
	b.relayout()
}

// setCoverSize records the intrinsic bitmap size. FillContain letterboxes the
// image inside the fixed card cover box, so badge geometry must use the
// displayed image rectangle, not the box rectangle.
func (b *coverBadgeBox) setCoverSize(w, h int) {
	iw, ih := float32(w), float32(h)
	if iw <= 0 || ih <= 0 {
		iw, ih = cardCoverWidth, cardCoverHeight
	}
	if b.imageW == iw && b.imageH == ih {
		return
	}
	b.imageW, b.imageH = iw, ih
	b.relayout()
}

func (b *coverBadgeBox) relayout() {
	if b.content == nil {
		return
	}
	b.content.Layout.Layout(b.content.Objects, b.content.Size())
	b.content.Refresh()
}

type coverBadgeLayout struct {
	box *coverBadgeBox
}

const coverBadgeSize = 26

func (l *coverBadgeLayout) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	b := l.box
	coverW, coverH := float32(cardCoverWidth), float32(cardCoverHeight)
	half := float32(dotHitSize) / 2
	x := (size.Width-coverW)/2 + b.jiggle
	b.cover.Resize(fyne.NewSize(coverW, coverH))
	b.cover.Move(fyne.NewPos(x, half))

	// FillContain keeps the bitmap aspect ratio and centers it inside the
	// cover box. Pin the dot to the visible bitmap's top-right vertex and put
	// the action badge just inside that vertex.
	iw, ih := b.imageW, b.imageH
	if iw <= 0 || ih <= 0 {
		iw, ih = coverW, coverH
	}
	scale := coverW / iw
	if hs := coverH / ih; hs < scale {
		scale = hs
	}
	drawW, drawH := iw*scale, ih*scale
	cornerX := x + (coverW-drawW)/2 + drawW
	cornerY := half + (coverH-drawH)/2
	badgeX := cornerX - coverBadgeSize - 4
	badgeY := cornerY + 4
	b.dot.Resize(fyne.NewSize(dotHitSize, dotHitSize))
	b.dot.Move(fyne.NewPos(badgeX, badgeY))
	b.download.Resize(fyne.NewSize(coverBadgeSize, coverBadgeSize))
	b.download.Move(fyne.NewPos(badgeX, badgeY))
	b.remove.Resize(fyne.NewSize(coverBadgeSize, coverBadgeSize))
	b.remove.Move(fyne.NewPos(badgeX, badgeY))
}

func (l *coverBadgeLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(cardCoverWidth, cardCoverHeight+dotHitSize/2)
}

func cardHoverText(b *model.Book) string {
	if b == nil || strings.TrimSpace(b.Title) == "" {
		return "单击封面查看详情；友/我打开分区"
	}
	text := fmt.Sprintf("《%s》：单击封面查看详情；友/我打开分区", b.Title)
	if len(b.AliasPaths) > 0 {
		text += fmt.Sprintf("；检测到 %d 个 ASIN 后缀同名文件（不由本应用管理）", len(b.AliasPaths))
	}
	return text
}

func azw3HoverText(b *model.Book) string {
	switch {
	case b == nil:
		return "AZW3：下载、转换并推送到 Kindle"
	case b.Shelf != "" && shelfReady(b.Shelf):
		return "AZW3：Kindle 上有文件；点击确认删除"
	case hasLocal(b):
		return "AZW3：已生成；点击推送到 Kindle"
	case b.Shelf != "":
		// Truncated or externally removed device file; the click rebuilds it.
		return "AZW3：Kindle 文件不可用；点击重新推送"
	default:
		return "AZW3：下载、转换并推送到 Kindle；队列中点击可取消"
	}
}

func friendHoverText(b *model.Book) string {
	if b == nil {
		return "书友公开内容：点击查看"
	}
	return fmt.Sprintf("书友公开内容 %d 条：点击查看热门划线、想法与书评", b.PublicNotes)
}

func mineHoverText(b *model.Book) string {
	if b == nil {
		return "我的微信读书笔记：点击查看"
	}
	return fmt.Sprintf("我的微信读书笔记 %d 条：点击查看", b.WereadNotes)
}

func updateDotHoverText() string {
	return "有更新：点击同步或重建本书"
}

// needsUpdate shows the sync badge for any note-count mismatch or stale file.
// The friend/own icons carry their own red/blue dots.
func needsUpdate(b *model.Book) bool {
	return b != nil && (b.Stale || b.Status == "有更新" || b.NotesOutOfSync ||
		b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes)
}

// hasLocal reports whether the book has a local AZW3: on the Kindle shelf or
// present in the staging directory. A cached intermediate EPUB does not count,
// or every un-converted download would show the green "downloaded" AZW3 icon.
// Stat the staged path instead of trusting Status: staleness checks overwrite
// Status with "有更新" even when the AZW3 is still there.
func hasLocal(b *model.Book) bool {
	if b == nil {
		return false
	}
	// Catalog scans compute this once per refresh. Searching must not stat
	// every card on every keystroke.
	return b.LocalAZW3
}

// shelfReady reports whether path names a usable, non-empty file. Shelf paths
// are catalog snapshots, so every click/tooltip decision re-checks the file.
func shelfReady(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func cardSpacer(height float32) fyne.CanvasObject {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(1, height))
	return r
}

func cardTitle(title string) string {
	runes := []rune(title)
	first := fitTitleLine(runes)
	rest := runes[len(first):]
	second := fitTitleLine(rest)
	if len(rest) > len(second) && len(second) > 0 {
		second = append(second[:len(second)-1], '…')
	}
	if len(second) == 0 {
		return string(first)
	}
	return string(first) + "\n" + string(second)
}

func fitTitleLine(runes []rune) []rune {
	for len(runes) > 0 {
		if fyne.MeasureText(string(runes), theme.TextSize(), fyne.TextStyle{}).Width <= 122 {
			break
		}
		runes = runes[:len(runes)-1]
	}
	return runes
}

func shortCardTitle(title string) string {
	runes := []rune(title)
	for len(runes) > 0 {
		if fyne.MeasureText(string(runes), 10, fyne.TextStyle{}).Width <= 104 {
			return string(runes)
		}
		runes = runes[:len(runes)-1]
	}
	return ""
}

func notesCountText(b *model.Book) string {
	if b.NotesCount == 0 && b.WereadNotes > 0 {
		return shortCount("云", b.WereadNotes)
	}
	if b.NotesCount == 0 {
		return "—"
	}
	// Keep the action row within a 148px card. The panel shows the cloud
	// count; the card only needs a stable local count.
	return shortCount("笔", b.NotesCount)
}

func badgeCount(prefix string, n int) string {
	return prefix + shortCount("", n)
}

func shortCount(prefix string, n int) string {
	if n > 99 {
		return prefix + "99+"
	}
	return fmt.Sprintf("%s%d", prefix, n)
}

func syncStateText(b *model.Book) string {
	if len(b.NewNotes) > 0 {
		return shortCount("待", len(b.NewNotes))
	}
	if b.WereadNotes > 0 {
		return shortCount("云", b.WereadNotes)
	}
	if b.NotesCount > 0 {
		return "✓"
	}
	return "—"
}

// CreateRenderer implements fyne.Widget.
func (c *bookCard) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(c.content)
}

// Tapped implements fyne.Tappable. The second tap on the same card within the
// platform double-click window opens the read-only detail page. Selection is
// applied on the first tap, so the grid never waits for Fyne's DoubleTappable
// dispatch delay.
func (c *bookCard) Tapped(e *fyne.PointEvent) {
	c.tip.click()
	if c.suppressTap {
		c.suppressTap = false
		return
	}
	if c.disabled || (c.ui.detail != nil && c.ui.detail.visible) {
		return
	}
	if c.ui.editMode {
		c.cancelPendingTap()
		c.ui.selectBook(c.book)
		return
	}
	// A tap directly on the cover opens the read-only detail sheet on the
	// first click. The title/count rows keep the old double-click behavior so
	// selecting a card does not surprise the user.
	if e != nil && e.Position.Y <= 4+6+cardCoverHeight+dotHitSize/2 {
		c.cancelPendingTap()
		b := c.ui.bookByID(c.book.BookID)
		if b == nil {
			b = c.book
		}
		c.ui.selectBook(b)
		c.ui.showBookDetail(b, detailOverview)
		return
	}
	// A tap on another card breaks any half-finished double tap on this one,
	// so clicking A, B, A quickly is three single clicks, not a double tap.
	for _, other := range c.ui.cards {
		if other != c {
			other.cancelPendingTap()
		}
	}
	now := time.Now()
	pos := fyne.Position{}
	if e != nil {
		pos = e.Position
	}
	if !c.lastTap.IsZero() && now.Sub(c.lastTap) <= c.tapWindow() && nearPoint(pos, c.lastTapPos) {
		c.lastTap = time.Time{}
		b := c.ui.bookByID(c.book.BookID)
		if b == nil {
			b = c.book
		}
		c.ui.selectBook(b)
		c.ui.showBookDetail(b, detailOverview)
		return
	}
	c.lastTap = now
	c.lastTapPos = pos
	c.ui.selectBook(c.book)
	if c.ui.win != nil && c.ui.win.Canvas() != nil {
		c.ui.win.Canvas().Focus(c)
	}
}

func (c *bookCard) tapWindow() time.Duration {
	if c.tapWindowOverride > 0 {
		return c.tapWindowOverride
	}
	if app := fyne.CurrentApp(); app != nil {
		if d := app.Driver().DoubleTapDelay(); d > 0 {
			return d
		}
	}
	return 350 * time.Millisecond
}

func (c *bookCard) cancelPendingTap() { c.lastTap = time.Time{} }

// allowAction debounces the state-changing card actions. A double click on a
// 24px icon must not enqueue then immediately cancel/duplicate the same job.
func (c *bookCard) allowAction(kind string) bool {
	now := time.Now()
	if c.lastActionKind == kind && now.Sub(c.lastAction) < 400*time.Millisecond {
		return false
	}
	c.lastAction = now
	c.lastActionKind = kind
	return true
}

func nearPoint(a, b fyne.Position) bool {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx+dy*dy <= 20*20
}

func (c *bookCard) showCover(img image.Image) {
	c.cover.Image = img
	c.cover.Show()
	c.cover.Refresh()
	c.placeholder.Hide()
	if c.coverBox != nil && img != nil {
		b := img.Bounds()
		c.coverBox.setCoverSize(b.Dx(), b.Dy())
	}
}

func (c *bookCard) applyTheme() {
	c.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	c.updateBorder()
	if c.coverBg != nil {
		if !c.ui.dark {
			if c.book.InWeRead {
				c.coverBg.FillColor = hex("#dbeafe")
			} else {
				c.coverBg.FillColor = hex("#f3f4f6")
			}
			c.coverText.Color = hex("#64748b")
			c.coverTitle.Color = hex("#334155")
		} else {
			c.coverBg.FillColor = hex("#1e3a8a")
			c.coverText.Color = color.White
			c.coverTitle.Color = hex("#cbd5e1")
		}
		if !hasLocal(c.book) {
			// No local book: a muted cover plus the download badge is the
			// whole "not on this device yet" signal.
			if c.ui.dark {
				c.coverBg.FillColor = hex("#111827")
				c.coverText.Color = hex("#64748b")
				c.coverTitle.Color = hex("#64748b")
			} else {
				c.coverBg.FillColor = hex("#e5e7eb")
				c.coverText.Color = hex("#9ca3af")
				c.coverTitle.Color = hex("#9ca3af")
			}
		}
		c.coverBg.Refresh()
		c.coverText.Refresh()
		c.coverTitle.Refresh()
	}
	c.friendCount.SetAccent(publicAccent(c.ui.dark))
	c.mineCount.SetAccent(ownAccent(c.ui.dark))
	c.applyCoverState()
}

// updateBorder draws selection/focus without fighting the theme-derived fill.
func (c *bookCard) updateBorder() {
	width := float32(1)
	stroke := theme.Color(theme.ColorNameInputBorder)
	switch {
	case c.focused:
		width, stroke = 2, theme.Color(theme.ColorNameFocus)
	case c.selected:
		width, stroke = 2, theme.Color(theme.ColorNamePrimary)
	}
	c.bg.StrokeWidth = width
	c.bg.StrokeColor = stroke
	c.bg.Refresh()
}

func (c *bookCard) refreshCounts() {
	c.friendCount.SetText(badgeCount("友", c.book.PublicNotes))
	c.mineCount.SetText(badgeCount("我", c.book.WereadNotes))
	c.friendCount.tip.setText(friendHoverText(c.book))
	c.mineCount.tip.setText(mineHoverText(c.book))
	local := hasLocal(c.book)
	red := color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	blue := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	// Mismatch dots compare local files with the cloud. Without a local AZW3
	// there is nothing to compare, so all status dots are cleared.
	c.friendCount.SetDot(red, local && c.book.PublicNotes != c.book.LocalPublicNotes)
	mineDot := blue
	if c.book.WereadNotes > c.book.LocalNotes {
		mineDot = red
	}
	c.mineCount.SetDot(mineDot, local && c.book.WereadNotes != c.book.LocalNotes)
	c.applyCoverState()
	// Count widths change after a sync ("我9" -> "我99+"). The badge grows,
	// so the action HBox must lay out again or the last glyph is clipped.
	// Refresh the whole card: the centered action row changed width and the
	// parent layout must re-run, not only the inner HBox at its old size.
	c.Refresh()
}

// applyCoverState keeps the cover treatment, download badge, delete badge and
// update dot mutually consistent. The delete badge only appears in edit mode
// for books that actually have a local AZW3.
func (c *bookCard) applyCoverState() {
	if c.book == nil || c.coverBox == nil {
		return
	}
	local := hasLocal(c.book)
	if local {
		c.cover.Translucency = 0
		c.download.Hide()
	} else {
		c.cover.Translucency = 0.55
		c.download.Show()
	}
	if c.editMode && local {
		c.remove.Show()
	} else {
		c.remove.Hide()
	}
	busy := c.ui.syncPending(c.book.BookID)
	warn := c.ui.syncWarn[c.book.BookID] != ""
	if !c.editMode && local && (needsUpdate(c.book) || busy || warn) {
		c.dot.Show()
		c.dot.setSyncState(busy, warn)
	} else {
		c.dot.setSyncState(false, false)
		c.dot.Hide()
	}
	c.cover.Refresh()
	if c.coverBg != nil {
		c.coverBg.Refresh()
	}
	c.coverBox.Refresh()
}

func (c *bookCard) setEditMode(on bool) {
	c.editMode = on
	if !on {
		c.coverBox.setJiggle(0)
	}
	c.applyCoverState()
}

func (c *bookCard) setJiggle(dx float32) {
	if c.editMode && c.coverBox != nil {
		c.coverBox.setJiggle(dx)
	}
}

func (c *bookCard) Disable()       { c.disabled = true }
func (c *bookCard) Enable()        { c.disabled = false }
func (c *bookCard) Disabled() bool { return c.disabled }

func (c *bookCard) setSelected(selected bool) {
	c.selected = selected
	c.updateBorder()
}

// FocusGained implements fyne.Focusable so Tab reaches every card.
func (c *bookCard) FocusGained() {
	if c.disabled {
		return
	}
	c.focused = true
	c.updateBorder()
}

// FocusLost implements fyne.Focusable.
func (c *bookCard) FocusLost() {
	c.focused = false
	c.updateBorder()
}

// TypedRune implements fyne.Focusable.
func (c *bookCard) TypedRune(rune) {}

// TypedKey implements fyne.Focusable. Enter opens the read-only detail sheet;
// Space only selects, matching the mouse single-click behavior.
func (c *bookCard) TypedKey(ev *fyne.KeyEvent) {
	if ev == nil || c.disabled || (c.ui.detail != nil && c.ui.detail.visible) {
		return
	}
	if c.ui.editMode {
		if ev.Name == fyne.KeyEscape {
			c.ui.exitEditMode()
		}
		return
	}
	c.tip.click()
	switch ev.Name {
	case fyne.KeyReturn, fyne.KeyEnter:
		c.cancelPendingTap()
		b := c.ui.bookByID(c.book.BookID)
		if b == nil {
			b = c.book
		}
		c.ui.selectBook(b)
		c.ui.showBookDetail(b, detailOverview)
	case fyne.KeySpace:
		c.ui.selectBook(c.book)
	case fyne.KeyLeft, fyne.KeyRight, fyne.KeyUp, fyne.KeyDown:
		c.ui.moveCardFocus(c, ev.Name)
	}
}

// MouseIn implements desktop.Hoverable.
func (c *bookCard) MouseIn(ev *desktop.MouseEvent) {
	if c.ui != nil && c.ui.hint != nil {
		c.ui.setHint("《" + c.book.Title + "》：单击封面看详情；方向键移动")
	}
	c.tip.in(ev)
	if !c.selected {
		c.bg.FillColor = theme.Color(theme.ColorNameHover)
		c.bg.Refresh()
	}
}

// MouseMoved implements desktop.Hoverable.
func (c *bookCard) MouseMoved(ev *desktop.MouseEvent) {
	c.tip.move(ev)
	if !c.pressing || ev == nil {
		return
	}
	dx := ev.Position.X - c.pressStart.X
	dy := ev.Position.Y - c.pressStart.Y
	if dx*dx+dy*dy > 8*8 {
		c.cancelLongPress()
	}
}

const longPressDelay = 550 * time.Millisecond

// MouseDown starts the long-press timer that enters iOS-style cover editing.
func (c *bookCard) MouseDown(ev *desktop.MouseEvent) {
	if ev == nil || c.disabled || c.editMode || (c.ui.detail != nil && c.ui.detail.visible) {
		return
	}
	// Long press is a cover gesture, not a title/count-row gesture. The cover
	// box ends at card y = 4 (padding) + 6 (spacer) + cardCoverHeight + dot
	// band (14) = 174; the old 190 threshold let presses on the title's top
	// 8px start edit mode.
	if ev.Position.Y > 4+6+cardCoverHeight+dotHitSize/2 {
		return
	}
	c.cancelLongPress()
	c.pressing = true
	c.pressFired = false
	c.suppressTap = false
	c.pressStart = ev.Position
	c.pressTimer = time.AfterFunc(longPressDelay, func() {
		fyne.Do(func() {
			if !c.pressing || c.pressFired {
				return
			}
			c.pressFired = true
			c.suppressTap = true
			c.ui.enterEditMode()
		})
	})
}

// MouseUp implements desktop.Mouseable.
func (c *bookCard) MouseUp(*desktop.MouseEvent) { c.cancelLongPress() }

func (c *bookCard) cancelLongPress() {
	c.pressing = false
	if c.pressTimer != nil {
		c.pressTimer.Stop()
		c.pressTimer = nil
	}
}

// MouseOut implements desktop.Hoverable.
func (c *bookCard) MouseOut() {
	c.cancelLongPress()
	c.tip.out()
	if c.ui != nil {
		c.ui.setHint("单击封面查看详情")
	}
	c.applyTheme()
}

// Cursor implements desktop.Cursorable.
func (c *bookCard) Cursor() desktop.Cursor { return desktop.PointerCursor }

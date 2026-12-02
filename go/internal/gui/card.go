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
	bg                *canvas.Rectangle
	title             *widget.Label
	kindle            *iconAction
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
	dotBtn := newDotButton(hex("#ef4444"), func() {
		c.cancelPendingTap()
		if c.allowAction("update") {
			u.forceUpdate(b)
		}
	})
	dotBtn.a11y = "有更新，强制更新《" + b.Title + "》"
	dotBtn.tip.bind(tip, updateDotHoverText())
	c.dot = dotBtn
	if !needsUpdate(b) {
		c.dot.Hide()
	}
	// The update dot's center sits exactly on the cover's top-right corner:
	// only its lower-left quadrant overlaps the cover, the rest stays outside
	// the cover (and clear of the title/action rows).
	coverBox := newCoverDotBox(container.NewStack(c.placeholder, c.cover), c.dot)

	c.title = widget.NewLabel(cardTitle(b.Title))
	c.title.Alignment = fyne.TextAlignCenter
	// Card titles are already measured into at most two lines. Disable Fyne's
	// extra wrapping so a long CJK title cannot grow to a third line and push
	// the action row out of the card.
	c.title.Wrapping = fyne.TextWrapOff
	titleBox := container.NewCenter(container.NewGridWrap(fyne.NewSize(130, 42), c.title))

	c.kindle = newImageAction(cardIcon("azw3", true), cardIcon("azw3", false),
		hasLocal(b), hex("#10b981"), func() {
			c.cancelPendingTap()
			if c.allowAction("kindle") {
				u.toggleKindle(b)
			}
		})
	c.kindle.tip.bind(tip, azw3HoverText(b))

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
	c.actions = container.NewHBox(c.friendCount, c.mineCount, c.kindle)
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
	return c
}

const (
	cardCoverWidth  = 112
	cardCoverHeight = 150
)

// coverDotBox is the cover plus the red update dot. The dot's center is
// pinned to the cover's top-right corner, so only its lower-left quadrant
// overlaps the cover; the other three quadrants render outside the cover.
// The box carries an extra half-dot of height so the whole hit target stays
// inside the widget bounds and remains clickable.
type coverDotBox struct {
	widget.BaseWidget
	cover fyne.CanvasObject
	dot   fyne.CanvasObject
}

func newCoverDotBox(cover, dot fyne.CanvasObject) *coverDotBox {
	b := &coverDotBox{cover: cover, dot: dot}
	b.ExtendBaseWidget(b)
	return b
}

func (b *coverDotBox) CreateRenderer() fyne.WidgetRenderer {
	return &coverDotRenderer{box: b, objects: []fyne.CanvasObject{b.cover, b.dot}}
}

type coverDotRenderer struct {
	box     *coverDotBox
	objects []fyne.CanvasObject
}

func (r *coverDotRenderer) Layout(size fyne.Size) {
	coverW, coverH := float32(cardCoverWidth), float32(cardCoverHeight)
	half := float32(dotHitSize) / 2
	x := (size.Width - coverW) / 2
	r.box.cover.Resize(fyne.NewSize(coverW, coverH))
	r.box.cover.Move(fyne.NewPos(x, half))
	r.box.dot.Resize(fyne.NewSize(dotHitSize, dotHitSize))
	r.box.dot.Move(fyne.NewPos(x+coverW-half, 0))
}

func (r *coverDotRenderer) MinSize() fyne.Size {
	return fyne.NewSize(cardCoverWidth, cardCoverHeight+dotHitSize/2)
}

func (r *coverDotRenderer) Refresh() {
	r.box.cover.Refresh()
	r.box.dot.Refresh()
}

func (r *coverDotRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *coverDotRenderer) Destroy()                     {}

func cardHoverText(b *model.Book) string {
	if b == nil || strings.TrimSpace(b.Title) == "" {
		return "双击查看详情；友/我打开分区"
	}
	return fmt.Sprintf("《%s》：双击查看详情；友/我打开分区", b.Title)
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

// needsUpdate shows the red cover dot for any note-count mismatch or stale
// file. The friend/own icons carry their own red/blue dots.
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
	if b.Shelf != "" && shelfReady(b.Shelf) {
		return true
	}
	// A stale Shelf snapshot must not hide a valid staged copy: fall through
	// to the staging check when the device file is missing or zero-byte.
	if b.Staged == "" {
		return false
	}
	info, err := os.Stat(b.Staged)
	// An interrupted conversion or external tool can leave a zero-byte file;
	// never advertise (or later copy) an empty AZW3 as a real local book.
	return err == nil && !info.IsDir() && info.Size() > 0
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
	if c.disabled || (c.ui.detail != nil && c.ui.detail.visible) {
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
		c.coverBg.Refresh()
		c.coverText.Refresh()
		c.coverTitle.Refresh()
	}
	c.friendCount.SetAccent(publicAccent(c.ui.dark))
	c.mineCount.SetAccent(ownAccent(c.ui.dark))
	c.kindle.applyTheme()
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
	c.kindle.tip.setText(azw3HoverText(c.book))
	red := color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	blue := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	c.friendCount.SetDot(red, c.book.PublicNotes != c.book.LocalPublicNotes)
	mineDot := blue
	if c.book.WereadNotes > c.book.LocalNotes {
		mineDot = red
	}
	c.mineCount.SetDot(mineDot, c.book.WereadNotes != c.book.LocalNotes)
	if needsUpdate(c.book) {
		c.dot.Show()
	} else {
		c.dot.Hide()
	}
	// Count widths change after a sync ("我9" -> "我99+"). The badge grows,
	// so the action HBox must lay out again or the last glyph is clipped.
	// Refresh the whole card: the centered action row changed width and the
	// parent layout must re-run, not only the inner HBox at its old size.
	c.Refresh()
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
	}
}

// MouseIn implements desktop.Hoverable.
func (c *bookCard) MouseIn(ev *desktop.MouseEvent) {
	if c.ui != nil && c.ui.hint != nil {
		c.ui.setHint("《" + c.book.Title + "》：双击查看详情；友/我打开分区")
	}
	c.tip.in(ev)
	if !c.selected {
		c.bg.FillColor = theme.Color(theme.ColorNameHover)
		c.bg.Refresh()
	}
}

// MouseMoved implements desktop.Hoverable.
func (c *bookCard) MouseMoved(ev *desktop.MouseEvent) { c.tip.move(ev) }

// MouseOut implements desktop.Hoverable.
func (c *bookCard) MouseOut() {
	c.tip.out()
	if c.ui != nil {
		c.ui.setHint("双击卡片查看详情")
	}
	c.applyTheme()
}

// Cursor implements desktop.Cursorable.
func (c *bookCard) Cursor() desktop.Cursor { return desktop.PointerCursor }

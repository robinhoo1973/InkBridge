package gui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"sync"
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

// legacyCardTree restores the pre-compositing widget tree as an escape hatch.
// The compact renderer is the default; set INKBRIDGE_LEGACY_CARD_TREE=1 to
// compare or roll back without a code change.
var legacyCardTree = os.Getenv("INKBRIDGE_LEGACY_CARD_TREE") == "1"

// bookCard is a tappable cover card used by the catalog grid. It mirrors the
// Card: cover, two-line title, USB/Kindle/notes actions.
type bookCard struct {
	widget.BaseWidget
	ui                *ui
	book              *model.Book
	cover             *canvas.Image
	coverBg           *canvas.Rectangle
	coverText         *canvas.Text
	coverTitle        *canvas.Text
	dot               *dotButton
	download          *coverActionBadge
	transport         *coverTransportBadge
	bg                *canvas.Rectangle
	hotCount          *countBadge
	friendCount       *countBadge
	mineCount         *countBadge
	progressBars      *dualProgress
	tip               hoverTip
	lastTap           time.Time
	lastTapPos        fyne.Position
	tapWindowOverride time.Duration
	lastAction        time.Time
	lastActionKind    string
	disabled          bool

	// Hover is dwell-gated on the xrdp/software path: sweeping across the grid
	// must not dirty the canvas for every card crossing. The fill/border and
	// status hint appear only after the pointer settles.
	hoverTimer *time.Timer
	hoverSeq   uint64
	hovered    bool
	hoverShown bool
	hoverDwell time.Duration
	// activeTip is the badge/card hover tip currently under the pointer. The
	// badges are not Hoverable (that would steal the card's MouseOut), so the
	// card hit-tests their rects and routes the matching tooltip itself.
	activeTip *hoverTip

	// compact renderer state
	compact       bool
	titleLine1    *canvas.Text
	titleLine2    *canvas.Text
	coverSrc      image.Image
	titleFull     string
	titleFit      int
	marqueeIdx    int
	marqueeOn     bool
	marqueeGen    uint64
	marqueeFrames []string
	marqueeTimer  *time.Timer

	// legacy tree state (INKBRIDGE_LEGACY_CARD_TREE=1)
	placeholder fyne.CanvasObject
	coverBox    *coverBadgeBox
	title       *widget.Label
	actions     *fyne.Container
	content     fyne.CanvasObject
}

func newBookCard(u *ui, b *model.Book) *bookCard {
	if legacyCardTree {
		return newLegacyBookCard(u, b)
	}
	return newCompactBookCard(u, b)
}

// newBookCardBase builds the state and small action widgets shared by both
// card renderers. It deliberately does not build the title/cover containers so
// the compact path never allocates them.
func newBookCardBase(u *ui, b *model.Book) *bookCard {
	c := &bookCard{ui: u, book: b}
	tip := u.tooltipManager()
	c.tip.bind(tip, cardHoverText(b))
	c.bg = canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	c.bg.CornerRadius = 8
	c.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	c.bg.StrokeWidth = 1

	c.cover = canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	c.cover.FillMode = canvas.ImageFillContain
	// Software painting on the Pi re-samples the cover every frame; the
	// fastest scaler is visually indistinguishable at 112px and much cheaper.
	c.cover.ScaleMode = canvas.ImageScaleFastest
	c.cover.SetMinSize(fyne.NewSize(cardCoverWidth, cardCoverHeight))
	c.cover.Hide()
	c.coverBg = canvas.NewRectangle(hex("#1e3a8a"))
	c.coverBg.SetMinSize(fyne.NewSize(cardCoverWidth, cardCoverHeight))
	c.coverBg.CornerRadius = 4
	c.coverText = canvas.NewText("书", color.White)
	c.coverText.TextSize = 30
	c.coverText.Alignment = fyne.TextAlignCenter
	c.coverTitle = canvas.NewText(shortCardTitle(b.Title), theme.Color(theme.ColorNameDisabled))
	c.coverTitle.TextSize = 10
	c.coverTitle.Alignment = fyne.TextAlignCenter

	c.dot = newDotButton(hex("#2563eb"), func() {
		c.cancelPendingTap()
		if c.allowAction("update") && c.book != nil {
			u.forceUpdate(c.book)
		}
	})
	c.dot.a11y = "有更新，同步《" + b.Title + "》"
	c.dot.tip.bind(tip, updateDotHoverText())
	if !needsUpdate(b) {
		c.dot.Hide()
	}
	// The sync badge sits in the same inside-corner slot as download/delete.
	c.download = newCoverActionBadge("↓", hex("#0f766e"), func() {
		c.cancelPendingTap()
		if c.book == nil {
			return
		}
		// Cancel must not be debounced: a user can start a download and click
		// the same badge to cancel it within the 400ms action window.
		if c.ui.downloadPending(c.book.BookID) {
			// Cancel the download/sync that put the red x here, not an
			// unrelated active job for the same book.
			c.ui.cancelDownloadJob(c.book)
			return
		}
		if !c.allowAction("download") {
			return
		}
		c.ui.downloadBook(c.book)
	})
	c.download.a11y = "下载并同步《" + b.Title + "》"
	c.download.tip.bind(tip, "下载并同步笔记到 Kindle")
	c.transport = newCoverTransportBadge()
	c.transport.Hide()
	c.progressBars = newDualProgress(tip)
	c.progressBars.onTap = c.selectSelf
	c.progressBars.Hide()

	c.hotCount = newCountBadge("hot", hotAccent(u.dark), badgeCount("热", b.HotNotes), func() {
		c.cancelPendingTap()
		if c.book != nil {
			c.selectSelf()
			u.showBookDetail(c.book, detailPublic)
		}
	})
	c.hotCount.tip.bind(tip, hotHoverText(b))
	c.friendCount = newCountBadge("friend", publicAccent(u.dark), badgeCount("友", b.FriendNotes), func() {
		c.cancelPendingTap()
		if c.book != nil {
			c.selectSelf()
			u.showBookDetail(c.book, detailPublic)
		}
	})
	c.friendCount.tip.bind(tip, friendHoverText(b))
	c.mineCount = newCountBadge("own", ownAccent(u.dark), badgeCount("我", b.WereadNotes), func() {
		c.cancelPendingTap()
		if c.book != nil {
			c.selectSelf()
			u.showBookDetail(c.book, detailMine)
		}
	})
	c.mineCount.tip.bind(tip, mineHoverText(b))
	return c
}

func newCardTitleText(text string) *canvas.Text {
	t := canvas.NewText(text, theme.Color(theme.ColorNameForeground))
	t.TextSize = theme.TextSize()
	t.Alignment = fyne.TextAlignCenter
	return t
}

func newCompactBookCard(u *ui, b *model.Book) *bookCard {
	c := newBookCardBase(u, b)
	c.compact = true
	c.titleLine1 = newCardTitleText("")
	c.titleLine2 = newCardTitleText("")
	c.titleLine2.Hide()
	c.setTitleText(b.Title)
	c.ExtendBaseWidget(c)
	c.refreshCounts()
	c.applyTheme()
	return c
}

// newLegacyBookCard keeps the old container tree for the fallback flag.
func newLegacyBookCard(u *ui, b *model.Book) *bookCard {
	c := newBookCardBase(u, b)
	placeholderText := container.NewVBox(
		container.NewCenter(c.coverText),
		container.NewCenter(c.coverTitle),
	)
	c.placeholder = container.NewStack(c.coverBg, container.NewCenter(placeholderText))

	c.coverBox = newCoverBadgeBox(container.NewStack(c.placeholder, c.cover), c.dot, c.download, c.transport)
	coverBox := c.coverBox

	c.title = widget.NewLabel(cardTitle(b.Title))
	c.title.Alignment = fyne.TextAlignCenter
	// Card titles are already measured into at most two lines. Disable Fyne's
	// extra wrapping so a long CJK title cannot grow to a third line and push
	// the action row out of the card.
	c.title.Wrapping = fyne.TextWrapOff
	titleBox := container.NewCenter(container.NewGridWrap(fyne.NewSize(130, 42), c.title))

	// Center the action row under the centered cover and title; a bare HBox
	// would hug the card's left edge on wider cells.
	c.actions = container.NewHBox(c.hotCount, c.friendCount, c.mineCount)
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

// coverBadgeBox is the cover plus its top-right state badges. The update dot's
// center is pinned to the cover's top-right corner; the download badge sits
// inside that corner. A small extra band above the cover keeps the outside
// half of the update dot clickable.
type coverBadgeBox struct {
	widget.BaseWidget
	content   *fyne.Container
	cover     fyne.CanvasObject
	dot       fyne.CanvasObject
	download  fyne.CanvasObject
	transport fyne.CanvasObject
	imageW    float32
	imageH    float32
}

func newCoverBadgeBox(cover, dot, download, transport fyne.CanvasObject) *coverBadgeBox {
	b := &coverBadgeBox{cover: cover, dot: dot, download: download, transport: transport}
	b.content = container.NewWithoutLayout(cover, dot, download, transport)
	b.content.Layout = &coverBadgeLayout{box: b}
	b.ExtendBaseWidget(b)
	return b
}

func (b *coverBadgeBox) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(b.content)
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
	x := (size.Width - coverW) / 2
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
	b.transport.Resize(fyne.NewSize(coverBadgeSize, coverBadgeSize))
	b.transport.Move(fyne.NewPos(badgeX, cornerY+drawH-coverBadgeSize-4))
}

func (l *coverBadgeLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(cardCoverWidth, cardCoverHeight+dotHitSize/2)
}

func cardHoverText(b *model.Book) string {
	if b == nil || strings.TrimSpace(b.Title) == "" {
		return "单击封面查看详情；友/我打开分区"
	}
	text := fmt.Sprintf("《%s》：单击封面查看详情；友/我打开分区", b.Title)
	if !noteCountsKnown(b) {
		text += "；笔记缓存读取失败，热/友/我计数未知"
	}
	if len(b.AliasPaths) > 0 {
		text += fmt.Sprintf("；检测到 %d 个 ASIN 后缀同名文件（不由本应用管理）", len(b.AliasPaths))
	}
	switch {
	case b.Transport == model.TransportCloud && (b.CloudState == model.DeliveryPending || b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryDownloaded):
		text += "；通过 Kindle 云端投送"
	case b.Transport == model.TransportUSB && b.Shelf != "":
		text += "；通过 USB 传输"
	}
	if b.LocalAZW3 {
		if b.ReadingProgress > 0 || b.ReadingUpdated > 0 {
			text += fmt.Sprintf("；微信读书进度 %d%%", b.ReadingProgress)
		}
		if b.LocalReadingProgress >= 0 {
			text += fmt.Sprintf("；Kindle 本地进度 %d%%", b.LocalReadingProgress)
		} else {
			text += "；Kindle 本地进度未知"
		}
	}
	return text
}

func noteCountsKnown(b *model.Book) bool {
	return b != nil && !b.NoteCountsUnknown
}

func hotHoverText(b *model.Book) string {
	if b == nil {
		return "热点划线：点击查看"
	}
	if !noteCountsKnown(b) {
		return "热点划线数量未知：笔记缓存读取失败；点击查看书友热门内容"
	}
	return fmt.Sprintf("热点划线 %s 条：点击查看书友热门内容", exactCount(b.HotNotes))
}

func friendHoverText(b *model.Book) string {
	if b == nil {
		return "友人内容：点击查看"
	}
	if !noteCountsKnown(b) {
		return "友人内容数量未知：笔记缓存读取失败；点击查看书友想法与书评"
	}
	return fmt.Sprintf("友人内容 %s 条：点击查看书友想法与书评", exactCount(b.FriendNotes))
}

func mineHoverText(b *model.Book) string {
	if b == nil {
		return "我的微信读书笔记：点击查看"
	}
	if !noteCountsKnown(b) {
		return "我的微信读书笔记数量未知：笔记缓存读取失败；点击查看"
	}
	return fmt.Sprintf("我的微信读书笔记 %s 条：点击查看", exactCount(b.WereadNotes))
}

func updateDotHoverText() string {
	return "有更新：点击同步或重建本书"
}

// needsUpdate shows the sync badge for any note-count mismatch or stale file.
// The friend/own icons carry their own red/blue dots.
func needsUpdate(b *model.Book) bool {
	if b == nil {
		return false
	}
	// A failed note-cache read makes all counts zero. These signals do not
	// depend on those counts and must still show.
	if b.Stale || b.Status == "有更新" || len(b.NewNotes) > 0 ||
		(b.Transport == model.TransportCloud && b.CloudState == model.DeliveryDownloaded) {
		return true
	}
	if !noteCountsKnown(b) {
		// Never compare the zero placeholders with the local build; that
		// painted the Windows false "有更新" badge.
		return false
	}
	return b.NotesOutOfSync || b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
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

var cardTitleCache sync.Map // title -> single-line truncated label

// cardTitle returns one ellipsised line. The full title is kept separately by
// the card so hovering can scroll it without re-measuring every frame.
func cardTitle(title string) string {
	if v, ok := cardTitleCache.Load(title); ok {
		return v.(string)
	}
	out, _ := truncateCardTitle(title)
	cardTitleCache.Store(title, out)
	return out
}

// truncateCardTitle returns the single-line label and the number of runes
// that fit before the ellipsis. The same measurement drives the hover
// marquee so both views use one truncation policy.
func truncateCardTitle(title string) (string, int) {
	runes := []rune(strings.TrimSpace(title))
	fit := fitTitleLine(runes)
	if len(fit) >= len(runes) {
		return string(fit), len(fit)
	}
	if len(fit) <= 1 {
		return "…", 0
	}
	fit = fit[:len(fit)-1]
	return string(fit) + "…", len(fit)
}

// cardTitleFitWidth is the pixel budget used by both the static ellipsis and
// the hover marquee window.
const cardTitleFitWidth = float32(122)

func fitTitleLine(runes []rune) []rune {
	for len(runes) > 0 {
		if fyne.MeasureText(string(runes), theme.TextSize(), fyne.TextStyle{}).Width <= cardTitleFitWidth {
			break
		}
		runes = runes[:len(runes)-1]
	}
	return runes
}

var shortTitleCache sync.Map // title -> placeholder label

func shortCardTitle(title string) string {
	if v, ok := shortTitleCache.Load(title); ok {
		return v.(string)
	}
	runes := []rune(title)
	for len(runes) > 0 {
		if fyne.MeasureText(string(runes), 10, fyne.TextStyle{}).Width <= 104 {
			out := string(runes)
			shortTitleCache.Store(title, out)
			return out
		}
		runes = runes[:len(runes)-1]
	}
	shortTitleCache.Store(title, "")
	return ""
}

func notesCountText(b *model.Book) string {
	if !noteCountsKnown(b) {
		return "笔记?"
	}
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

// badgeCount is intentionally not abbreviated: the card is widened to fit up
// to seven digits instead of showing "99+".
func badgeTextWidth(prefix string, n int, size float32) float32 {
	return fyne.MeasureText(badgeCount(prefix, n), size, fyne.TextStyle{Bold: true}).Width + countBadgeGutter
}

func badgeCount(prefix string, n int) string {
	if n < 0 {
		n = 0
	}
	return prefix + compactCount(n)
}

// compactCount keeps the three-badge row inside the compact card. It uses
// integer truncation (not rounding) so 9,999,999 renders as 999.9万.
func compactCount(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 10000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 100000000 {
		return compactUnit(n, 10000, "万")
	}
	return compactUnit(n, 100000000, "亿")
}

func compactUnit(n, unit int, suffix string) string {
	whole := n / unit
	tenth := (n % unit) * 10 / unit
	if tenth == 0 {
		return fmt.Sprintf("%d%s", whole, suffix)
	}
	return fmt.Sprintf("%d.%d%s", whole, tenth, suffix)
}

func exactCount(n int) string {
	if n < 0 {
		n = 0
	}
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func shortCount(prefix string, n int) string {
	if n > 99 {
		return prefix + "99+"
	}
	return fmt.Sprintf("%s%d", prefix, n)
}

func syncStateText(b *model.Book) string {
	if !noteCountsKnown(b) {
		return "笔记?"
	}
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

// CreateRenderer implements fyne.Widget. The compact path returns a fixed
// layout with no containers; the legacy flag keeps the old tree available.
func (c *bookCard) CreateRenderer() fyne.WidgetRenderer {
	if c.compact {
		return newBookCardRenderer(c)
	}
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
	// A tap directly on the cover opens the read-only detail sheet on the
	// first click. The title/count rows keep the old double-click behavior so
	// selecting a card does not surprise the user.
	coverBottom := float32(4 + 6 + cardCoverHeight + dotHitSize/2)
	if c.compact {
		// The compact renderer places the cover at cardTopPad and the title
		// cardTitleGap below it; the legacy band would also swallow the top of
		// the title row.
		coverBottom = cardTopPad + cardCoverHeight
	}
	// The detail shortcut belongs to the visible cover, not to the card's
	// blank side margins: require X to be inside the centered 112px cover too.
	coverLeft := (c.Size().Width - cardCoverWidth) / 2
	if e != nil && e.Position.Y <= coverBottom &&
		e.Position.X >= coverLeft && e.Position.X <= coverLeft+cardCoverWidth {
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
	c.selectSelf()
}

// selectSelf updates the catalog selection and keyboard focus from any
// non-cover part of the card. Card taps, count badges and the progress bar all
// route through here so the highlighted book always matches what was clicked.
func (c *bookCard) selectSelf() {
	if c == nil || c.ui == nil || c.book == nil {
		return
	}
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
	c.coverSrc = img
	if c.compact {
		c.refreshCoverArt()
	} else {
		c.cover.Image = img
		c.cover.Show()
		if c.coverBox != nil && img != nil {
			b := img.Bounds()
			c.coverBox.setCoverSize(b.Dx(), b.Dy())
		}
	}
	c.hidePlaceholder()
	c.cover.Refresh()
}

// refreshCoverArt recomposes the display-sized cover bitmap. Compose results
// are cached by book/cover identity, theme, local state and scale.
func (c *bookCard) refreshCoverArt() {
	if !c.compact {
		return
	}
	if c.coverSrc == nil {
		c.cover.Hide()
		return
	}
	if art := cardCoverArt(c.coverSrc, c.book, c.ui.dark, canvasScale()); art != nil {
		c.cover.Image = art
		c.cover.Show()
		c.cover.Refresh()
	}
}

func (c *bookCard) hidePlaceholder() {
	if c.placeholder != nil {
		c.placeholder.Hide()
		return
	}
	c.coverBg.Hide()
	c.coverText.Hide()
	c.coverTitle.Hide()
}

func (c *bookCard) showPlaceholder() {
	if c.placeholder != nil {
		c.placeholder.Show()
		return
	}
	c.coverBg.Show()
	c.coverText.Show()
	c.coverTitle.Show()
}

func (c *bookCard) applyTheme() {
	c.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	c.updateBorder()
	if c.coverBg != nil {
		bg, glyph, title := coverPlaceholderColors(c.ui.dark, c.book != nil && c.book.InWeRead, hasLocal(c.book))
		c.coverBg.FillColor = bg
		c.coverText.Color = glyph
		c.coverTitle.Color = title
		c.coverBg.Refresh()
		c.coverText.Refresh()
		c.coverTitle.Refresh()
	}
	for _, line := range []*canvas.Text{c.titleLine1, c.titleLine2} {
		if line != nil {
			line.Color = theme.Color(theme.ColorNameForeground)
			line.Refresh()
		}
	}
	c.hotCount.SetAccent(hotAccent(c.ui.dark))
	c.friendCount.SetAccent(publicAccent(c.ui.dark))
	c.mineCount.SetAccent(ownAccent(c.ui.dark))
	if c.progressBars != nil {
		// dualProgress captures its track color at construction; without this
		// a theme switch leaves the old variant's grey behind the blue fill.
		c.progressBars.track.FillColor = theme.Color(theme.ColorNameInputBorder)
		c.progressBars.track.Refresh()
	}
	c.refreshReadingProgress()
	c.applyCoverState()
	c.Refresh()
}

// updateBorder draws the selection and hover affordances. Selection is
// derived from ui.selected, never stored on the recycled card, so a pooled
// card cannot keep a stale ring when it is rebound to another book.
func (c *bookCard) updateBorder() {
	width := float32(1)
	stroke := theme.Color(theme.ColorNameInputBorder)
	var shadow canvas.Shadow
	selected := c.ui != nil && c.ui.selected != nil && c.book != nil &&
		c.ui.selected.BookID == c.book.BookID
	if selected {
		width, stroke = 3, theme.Color(theme.ColorNamePrimary)
	}
	if c.hoverShown {
		if !selected {
			width, stroke = 2, theme.Color(theme.ColorNamePrimary)
		}
		shadow = canvas.Shadow{
			Color:      theme.Color(theme.ColorNameShadow),
			BlurRadius: 6,
			Offset:     fyne.NewPos(0, 2),
			Variant:    canvas.DropShadow,
		}
	}
	c.bg.StrokeWidth = width
	c.bg.StrokeColor = stroke
	c.bg.Shadow = shadow
	c.bg.Refresh()
}

func (c *bookCard) refreshCounts() {
	known := noteCountsKnown(c.book)
	hotText := badgeCount("热", c.book.HotNotes)
	friendText := badgeCount("友", c.book.FriendNotes)
	mineText := badgeCount("我", c.book.WereadNotes)
	if !known {
		hotText, friendText, mineText = "热 ?", "友 ?", "我 ?"
	}
	// Seven-digit values use 万/亿; shrink only those rows that would
	// otherwise overflow the compact card. Normal rows keep 11px. CJK
	// fallback fonts on CI are wider than the desktop default, so 7/6px
	// remain as a last resort for the extreme-count row.
	size := float32(6)
	available := cardMinWidth - cardCountGapX*2
	if known {
		for _, candidate := range []float32{11, 10, 9, 8, 7, 6} {
			needed := badgeTextWidth("热", c.book.HotNotes, candidate) +
				badgeTextWidth("友", c.book.FriendNotes, candidate) +
				badgeTextWidth("我", c.book.WereadNotes, candidate)
			if needed <= available {
				size = candidate
				break
			}
		}
	} else {
		// The row renders "热 ?"/"友 ?"/"我 ?". Measure that label only;
		// measuring the zero counts would understate the width.
		for _, candidate := range []float32{11, 10, 9, 8, 7, 6} {
			labelWidth := fyne.MeasureText("热 ?", candidate, fyne.TextStyle{Bold: true}).Width + countBadgeGutter
			if labelWidth*3 <= available {
				size = candidate
				break
			}
		}
	}
	c.hotCount.SetTextSize(size)
	c.friendCount.SetTextSize(size)
	c.mineCount.SetTextSize(size)
	c.hotCount.SetText(hotText)
	c.friendCount.SetText(friendText)
	c.mineCount.SetText(mineText)
	if known {
		c.hotCount.SetExact(exactCount(c.book.HotNotes) + " 条")
		c.friendCount.SetExact(exactCount(c.book.FriendNotes) + " 条")
		c.mineCount.SetExact(exactCount(c.book.WereadNotes) + " 条")
	} else {
		c.hotCount.SetExact("数量未知")
		c.friendCount.SetExact("数量未知")
		c.mineCount.SetExact("数量未知")
	}
	c.hotCount.tip.setText(hotHoverText(c.book))
	c.friendCount.tip.setText(friendHoverText(c.book))
	c.mineCount.tip.setText(mineHoverText(c.book))
	local := hasLocal(c.book)
	red := color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	blue := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	// Split counts fall back to the total when an older local build has no
	// hot/friend metadata (-1). Unknown counts never produce a mismatch dot:
	// the zero counters are placeholders, not measurements.
	hotMismatch, friendMismatch, mineMismatch := false, false, false
	if known {
		hotMismatch = c.book.PublicNotes != c.book.LocalPublicNotes
		if c.book.LocalHotNotes >= 0 {
			hotMismatch = c.book.HotNotes != c.book.LocalHotNotes
		}
		friendMismatch = c.book.PublicNotes != c.book.LocalPublicNotes
		if c.book.LocalFriendNotes >= 0 {
			friendMismatch = c.book.FriendNotes != c.book.LocalFriendNotes
		}
		mineMismatch = c.book.WereadNotes != c.book.LocalNotes
	}
	c.hotCount.SetMismatch(local && hotMismatch)
	c.friendCount.SetMismatch(local && friendMismatch)
	if local && hotMismatch {
		c.hotCount.tip.setText(hotHoverText(c.book) + "；与本地不一致")
	}
	if local && friendMismatch {
		c.friendCount.tip.setText(friendHoverText(c.book) + "；与本地不一致")
	}
	c.hotCount.SetDot(red, local && hotMismatch)
	c.friendCount.SetDot(red, local && friendMismatch)
	mineDot := blue
	if c.book.WereadNotes > c.book.LocalNotes {
		mineDot = red
	}
	c.mineCount.SetMismatch(local && mineMismatch)
	c.mineCount.SetDot(mineDot, local && mineMismatch)
	c.tip.setText(cardHoverText(c.book))
	c.refreshReadingProgress()
	c.applyCoverState()
	// Count widths change after a sync ("我9" -> "我99+"). The renderer's
	// Refresh re-runs the fixed layout, so the last glyph cannot be clipped.
	c.Refresh()
}

func (c *bookCard) setTitleText(title string) {
	c.stopTitleMarquee()
	c.titleFull = strings.TrimSpace(title)
	display, fit := truncateCardTitle(c.titleFull)
	c.titleFit = fit
	if c.title != nil {
		c.title.SetText(display)
	}
	if c.titleLine1 == nil {
		return
	}
	c.titleLine1.Text = display
	c.titleLine1.Refresh()
	c.titleLine2.Text = ""
	c.titleLine2.Hide()
	c.titleLine2.Refresh()
}

func (c *bookCard) titleHovered(ev *desktop.MouseEvent) bool {
	if ev == nil || !c.compact || c.titleLine1 == nil || !c.titleLine1.Visible() {
		return false
	}
	titleY := float32(cardTopPad + cardCoverHeight + cardTitleGap)
	left := (c.Size().Width - cardTitleWidth) / 2
	return ev.Position.Y >= titleY-2 && ev.Position.Y <= titleY+cardTitleLineH+2 &&
		ev.Position.X >= left && ev.Position.X <= left+cardTitleWidth
}

func (c *bookCard) startTitleMarquee() {
	if c == nil || c.marqueeOn || c.titleLine1 == nil {
		return
	}
	if len([]rune(c.titleFull)) <= c.titleFit || c.titleFit < 1 {
		return
	}
	c.marqueeOn = true
	c.marqueeIdx = 0
	c.marqueeGen++
	c.scheduleTitleMarquee(c.marqueeGen)
}

func (c *bookCard) scheduleTitleMarquee(gen uint64) {
	c.marqueeTimer = time.AfterFunc(140*time.Millisecond, func() {
		fyne.Do(func() {
			if !c.marqueeOn || gen != c.marqueeGen || c.titleLine1 == nil {
				return
			}
			c.marqueeIdx++
			c.titleLine1.Text = c.marqueeTitle()
			c.titleLine1.Refresh()
			c.scheduleTitleMarquee(gen)
		})
	})
}

// marqueeFrameAt measures one rotation window. The old code took titleFit
// runes from the current offset without measuring, so a window of
// narrow-then-wide Latin glyphs (iiii…WWWW) could paint far past the 130px
// title box. Each window is measured once and cached by index (below), so the
// 7Hz marquee never re-measures on the Pi's software canvas.
func marqueeFrameAt(runes []rune, fit, start int) string {
	window := make([]rune, fit)
	for i := 0; i < fit; i++ {
		window[i] = runes[(start+i)%len(runes)]
	}
	for len(window) > 0 &&
		fyne.MeasureText(string(window)+"…", theme.TextSize(), fyne.TextStyle{}).Width > cardTitleFitWidth {
		window = window[:len(window)-1]
	}
	if len(window) == 0 {
		return "…"
	}
	return string(window) + "…"
}

func (c *bookCard) marqueeTitle() string {
	runes := []rune(c.titleFull)
	if len(runes) == 0 {
		return ""
	}
	if c.titleFit < 1 {
		return "…"
	}
	if c.marqueeFrames == nil {
		c.marqueeFrames = make([]string, len(runes))
	}
	idx := c.marqueeIdx % len(c.marqueeFrames)
	if frame := c.marqueeFrames[idx]; frame != "" {
		return frame
	}
	frame := marqueeFrameAt(runes, c.titleFit, idx)
	c.marqueeFrames[idx] = frame
	return frame
}

func (c *bookCard) stopTitleMarquee() {
	if c == nil {
		return
	}
	wasOn := c.marqueeOn
	c.marqueeOn = false
	c.marqueeGen++
	c.marqueeFrames = nil
	if c.marqueeTimer != nil {
		c.marqueeTimer.Stop()
		c.marqueeTimer = nil
	}
	if wasOn && c.titleLine1 != nil {
		c.titleLine1.Text = cardTitle(c.titleFull)
		c.titleLine1.Refresh()
	}
}

// rebind points a reused card at a refreshed catalog book. Action callbacks
// resolve c.book at click time, but titles, placeholder text and hover text
// are built once, so they must be updated here.
func (c *bookCard) rebind(b *model.Book) {
	if b == nil || c.book == b {
		return
	}
	// A virtualized card can be removed while hovered; Fyne will not deliver
	// MouseOut. Clear the dwell state before the card is reused for another
	// book so it cannot start life with a stale hover fill/border. A card that
	// stays mounted (a plain catalog refresh) keeps the pointer on it and Fyne
	// will not send another MouseIn, so restore the hover below.
	wasHovered := c.hovered
	c.clearHover()
	oldID, oldURL := c.book.BookID, c.book.CoverURL
	wasWeRead := c.book.InWeRead
	wasLocal := hasLocal(c.book)
	c.book = b
	// The update dot's accessible name embeds the book title. setSyncState
	// only rewrites it on a busy/warn transition, so a recycled card whose
	// flags stay false would otherwise keep announcing the previous book.
	if !c.dot.busy && !c.dot.warn {
		c.dot.a11y = "有更新，同步《" + b.Title + "》"
	}
	// Double-tap and action-debounce timestamps belong to the previous book:
	// reusing them could make the first click on the new binding open the
	// detail as a "second tap" or swallow its download/update action.
	c.cancelPendingTap()
	c.lastAction = time.Time{}
	c.lastActionKind = ""
	c.setTitleText(b.Title)
	c.coverTitle.Text = shortCardTitle(b.Title)
	c.coverTitle.Refresh()
	c.tip.setText(cardHoverText(b))
	c.refreshCounts()
	if wasWeRead != b.InWeRead || wasLocal != hasLocal(b) {
		// The placeholder tint depends on both the WeRead flag and the local
		// artifact flag; skipping the full card refresh halves catalog-refresh
		// cost when neither changed.
		c.applyTheme()
	}
	if wasHovered && c.Visible() {
		c.hovered = true
		c.hoverSeq++
		c.showHover()
	}
	// The shown image belongs to the previous book, so a recycled card must
	// clear it even when both books share the same cover URL (often "").
	coverChanged := oldID != b.BookID || oldURL != b.CoverURL
	if coverChanged {
		// Recycled card: do not keep the previous book's cover visible while
		// the new thumbnail loads.
		c.coverSrc = nil
		c.cover.Image = nil
		c.cover.Hide()
		c.showPlaceholder()
	}
	if coverChanged || !c.cover.Visible() {
		bound := b
		c.ui.loadCover(b, func(img image.Image) {
			// The card can be recycled to another book while the thumbnail
			// request is still in flight. Never paint the previous book's
			// cover onto the new binding.
			if c.book != bound {
				return
			}
			c.showCover(img)
		})
	}
	c.updateBorder()
}

// applyCoverState keeps the cover treatment, download badge and update dot
// mutually consistent.
func (c *bookCard) applyCoverState() {
	if c.book == nil {
		return
	}
	local := hasLocal(c.book)
	downloading := c.ui.downloadPending(c.book.BookID)
	kind := string(c.book.Transport)
	if kind == "" && local {
		kind = "usb"
	}
	showTransport := (kind == "usb" && local) ||
		(kind == "cloud" && (c.book.CloudState == model.DeliveryPending ||
			c.book.CloudState == model.DeliverySent ||
			c.book.CloudState == model.DeliveryDownloaded))
	if local {
		c.cover.Translucency = 0
	} else {
		c.cover.Translucency = 0.55
	}
	if showTransport {
		c.transport.SetKind(kind)
		c.transport.Show()
	} else {
		c.transport.Hide()
	}
	cloudWaiting := kind == "cloud" &&
		(c.book.CloudState == model.DeliverySent || c.book.CloudState == model.DeliveryPending) &&
		c.ui.svc.RootPath() == ""
	// An active/queued download always owns the corner slot so the user can
	// cancel it, even when the book is cloud-waiting or a local copy already
	// exists from an earlier build. This keeps the badge's meaning single:
	// ↓ = start, red × = cancel.
	switch {
	case downloading:
		c.download.Show()
	case local || (kind == "cloud" && c.book.CloudState == model.DeliveryDownloaded) || cloudWaiting:
		c.download.Hide()
	default:
		c.download.Show()
	}
	// A visible badge tooltip must disappear with its badge; otherwise a job
	// finishing under a still pointer leaves “下载并同步…” floating over an
	// empty corner until the mouse moves again.
	if c.activeTip == &c.download.tip && !c.download.Visible() {
		c.download.tip.out()
		c.activeTip = &c.tip
	}
	c.setDownloadBusy(downloading)
	busy := c.ui.syncPending(c.book.BookID)
	warn := c.ui.syncWarn[c.book.BookID] != ""
	if local && (needsUpdate(c.book) || busy || warn) {
		c.dot.Show()
		c.dot.setSyncState(busy, warn)
	} else {
		c.dot.setSyncState(false, false)
		c.dot.Hide()
	}
	if c.activeTip == &c.dot.tip && !c.dot.Visible() {
		c.dot.tip.out()
		c.activeTip = &c.tip
	}
	if c.compact {
		c.refreshCoverArt()
		return
	}
	c.cover.Refresh()
	if c.coverBg != nil {
		c.coverBg.Refresh()
	}
	if c.coverBox != nil {
		c.coverBox.Refresh()
	}
}

// setDownloadBusy turns the download badge into the red cancel glyph while
// the queue owns this book. The glyph is static on purpose: an animated
// spinner would repaint the whole software-rendered canvas every frame.
func (c *bookCard) setDownloadBusy(busy bool) {
	glyph := "↓"
	fill := hex("#0f766e")
	label := "下载并同步《" + c.book.Title + "》"
	tip := "下载并同步笔记到 Kindle"
	if busy {
		glyph = "×"
		fill = hex("#b91c1c")
		label = "取消下载《" + c.book.Title + "》"
		tip = "取消下载"
	}
	// rebind reuses a card for another book; update the accessible name even
	// when the glyph/fill already match the previous binding.
	c.download.a11y = label
	c.download.tip.setText(tip)
	if c.download.glyph.Text == glyph && c.download.circle.FillColor == fill {
		return
	}
	c.download.glyph.Text = glyph
	c.download.icon.Resource = coverActionIcon(glyph)
	c.download.circle.FillColor = fill
	c.download.icon.Refresh()
	c.download.Refresh()
}

func (c *bookCard) Disable()       { c.disabled = true }
func (c *bookCard) Enable()        { c.disabled = false }
func (c *bookCard) Disabled() bool { return c.disabled }

// MouseIn implements desktop.Hoverable. The card is the only hover target:
// badges no longer implement Hoverable, so entering a badge cannot deliver a
// card MouseOut and flicker the fill/tooltip.
//
// On the xrdp/software path, a sweep across the grid would otherwise dirty the
// whole canvas for every card crossing. Hover feedback is therefore dwell-gated:
// fast movement produces no repaint; after the pointer settles, one frame shows
// the border/fill and status hint. MouseOut cancels the pending frame.
func objectContains(pos fyne.Position, obj fyne.CanvasObject) bool {
	if obj == nil || !obj.Visible() {
		return false
	}
	p, s := obj.Position(), obj.Size()
	return pos.X >= p.X && pos.X <= p.X+s.Width && pos.Y >= p.Y && pos.Y <= p.Y+s.Height
}

// hoverTipAt chooses the most specific tooltip under a card-local position.
// The download/cancel badge is drawn above the update dot in the same corner,
// so it wins when both are mounted.
func (c *bookCard) hoverTipAt(pos fyne.Position) *hoverTip {
	if !c.compact {
		// Legacy cards nest the badges in padded containers, so their
		// Position is not card-relative; keep the card-wide tooltip there.
		return &c.tip
	}
	if c.download != nil && objectContains(pos, c.download) {
		return &c.download.tip
	}
	if c.dot != nil && objectContains(pos, c.dot) {
		return &c.dot.tip
	}
	for _, b := range []*countBadge{c.hotCount, c.friendCount, c.mineCount} {
		if objectContains(pos, b) {
			return &b.tip
		}
	}
	return &c.tip
}

func (c *bookCard) MouseIn(ev *desktop.MouseEvent) {
	c.activeTip = &c.tip
	if ev != nil {
		c.activeTip = c.hoverTipAt(ev.Position)
	}
	c.activeTip.in(ev)
	if c.titleHovered(ev) {
		c.startTitleMarquee()
	}
	if c.ui == nil || c.book == nil {
		return
	}
	c.hovered = true
	c.hoverSeq++
	seq := c.hoverSeq
	if c.hoverTimer != nil {
		c.hoverTimer.Stop()
	}
	dwell := c.hoverDwell
	if dwell <= 0 {
		dwell = 120 * time.Millisecond
	}
	c.hoverTimer = time.AfterFunc(dwell, func() {
		fyne.Do(func() {
			if c.hovered && c.hoverSeq == seq && c.Visible() {
				c.showHover()
			}
		})
	})
}

func (c *bookCard) showHover() {
	if c.ui == nil || c.book == nil {
		return
	}
	// Exactly one card may own the hover shadow. Fyne does not always deliver
	// MouseOut when a virtualized card is swapped, so clear the previous owner
	// explicitly before lighting this one.
	if prev := c.ui.hoverCard; prev != nil && prev != c {
		prev.clearHover()
	}
	c.ui.hoverCard = c
	c.hoverShown = true
	c.ui.setHint(cardHintText(c.book.Title))
	c.bg.FillColor = theme.Color(theme.ColorNameHover)
	c.updateBorder()
	c.bg.Refresh()
}

// clearHover cancels a pending dwell and removes an already-shown hover. It
// deliberately does not refresh when the hover was never shown: that is the
// fast-sweep path.
func (c *bookCard) clearHover() {
	c.hovered = false
	c.hoverSeq++
	if c.hoverTimer != nil {
		c.hoverTimer.Stop()
		c.hoverTimer = nil
	}
	if !c.hoverShown {
		if c.ui != nil && c.ui.hoverCard == c {
			c.ui.hoverCard = nil
		}
		return
	}
	c.hoverShown = false
	if c.ui != nil && c.ui.hoverCard == c {
		c.ui.hoverCard = nil
	}
	if c.ui != nil && c.ui.hint != nil && c.book != nil &&
		strings.HasPrefix(c.ui.hint.Text, "《"+c.book.Title+"》") {
		c.ui.setHint("单击封面查看详情")
	}
	c.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	c.updateBorder()
	c.bg.Refresh()
}

// detach stops per-card animation and hover state before a virtualized card
// is recycled. Cards removed from the grid receive no MouseOut, so the title
// marquee would otherwise keep scheduling frames at 7 Hz.
func (c *bookCard) detach() {
	if c == nil {
		return
	}
	if c.activeTip != nil {
		c.activeTip.out()
		c.activeTip = nil
	}
	c.stopTitleMarquee()
	c.clearHover()
	c.cancelPendingTap()
}

func cardHintText(title string) string {
	return "《" + title + "》：单击封面看详情；点击卡片选中"
}

// MouseMoved implements desktop.Hoverable.
func (c *bookCard) MouseMoved(ev *desktop.MouseEvent) {
	if ev != nil {
		tip := c.hoverTipAt(ev.Position)
		if tip != c.activeTip {
			if c.activeTip != nil {
				c.activeTip.out()
			}
			c.activeTip = tip
			tip.in(ev)
		} else if tip != nil {
			tip.move(ev)
		}
	}
	if c.titleHovered(ev) {
		c.startTitleMarquee()
	} else {
		c.stopTitleMarquee()
	}
}

// MouseOut implements desktop.Hoverable. Restore only the card fill and
// border: a full applyTheme refreshed the cover, placeholder and badge box on
// every pointer exit, which made sweeping across the grid stutter. The hint is
// reset only while it still belongs to this card, so a MouseIn for the next
// card is not clobbered.
func (c *bookCard) MouseOut() {
	if c.activeTip != nil {
		c.activeTip.out()
		c.activeTip = nil
	} else {
		c.tip.out()
	}
	c.stopTitleMarquee()
	// clearHover resets the hint/fill only when the dwell actually showed;
	// a fast sweep therefore schedules no frame.
	c.clearHover()
}

// Cursor implements desktop.Cursorable.
func (c *bookCard) Cursor() desktop.Cursor { return desktop.PointerCursor }

// AccessibilityLabel exposes the card's identity and download state. The
// custom renderer has no child labels that a screen reader can read, so the
// card itself must carry the semantic name.
func (c *bookCard) AccessibilityLabel() string {
	if c.book == nil {
		return ""
	}
	state := "未下载"
	if hasLocal(c.book) {
		state = c.book.Status
		if state == "" {
			state = "已下载"
		}
	}
	if c.book.Author != "" {
		return fmt.Sprintf("《%s》，%s，%s", c.book.Title, c.book.Author, state)
	}
	return fmt.Sprintf("《%s》，%s", c.book.Title, state)
}

func (c *bookCard) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

// refreshReadingProgress draws one thick bar: grey 100%, then the longer
// progress colour, then the shorter one on top. The bar itself carries the
// source tooltips; separate 微/K labels are no longer needed.
func (c *bookCard) refreshReadingProgress() {
	if c == nil || c.book == nil || c.progressBars == nil {
		return
	}
	b := c.book
	local := hasLocal(b)
	remoteOn := local && (b.ReadingProgress > 0 || b.ReadingUpdated > 0)
	localOn := local && b.LocalReadingProgress > 0
	pct := 0
	if remoteOn && b.ReadingProgress > pct {
		pct = b.ReadingProgress
	}
	if localOn && b.LocalReadingProgress > pct {
		pct = b.LocalReadingProgress
	}
	// One value: the higher of the two sources. Hide the grey-only track when
	// both are zero/unknown.
	if pct > 0 {
		c.progressBars.Show()
		c.progressBars.Set(pct, true)
	} else {
		c.progressBars.Hide()
		c.progressBars.Set(0, false)
	}
}

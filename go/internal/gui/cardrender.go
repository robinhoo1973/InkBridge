package gui

import (
	"fyne.io/fyne/v2"
)

// Fixed compact-card geometry. The card is deliberately laid out by hand: the
// previous Padded/VBox/HBox/Center/GridWrap/spacer tree cost dozens of canvas
// nodes per book, and Fyne 2.8 repaints the whole canvas for any dirty object.
const (
	// 8px spacing rhythm; keep the compact renderer's geometry in one place.
	cardTopPad     = float32(8)
	cardTitleGap   = float32(10)
	cardTitleBlock = float32(20)
	cardTitleLineH = float32(20)
	cardTitleWidth = float32(130)
	cardCountGapY  = float32(8)
	// 24 matches countBadgeRenderer.MinSize and the WCAG 2.5.8 minimum target
	// size; the old 22px strip left the three tappable count badges 2px short.
	cardCountHeight    = float32(24)
	cardCountGapX      = float32(4)
	cardMinWidth       = float32(148)
	cardMinHeight      = float32(238)
	cardBadgeInset     = float32(6)
	cardPlaceholderTop = float32(46)
	cardPlaceholderSub = float32(104)
	cardGridGap        = float32(12)
)

// bookCardRenderer lays the compact card out with absolute positions. It has
// no child containers; the only widgets below it are the three small action
// widgets (update dot, download badge, friend/mine counts), each of which
// renders itself with at most a couple of canvas objects.
type bookCardRenderer struct {
	card    *bookCard
	objects []fyne.CanvasObject
}

func newBookCardRenderer(c *bookCard) *bookCardRenderer {
	return &bookCardRenderer{
		card: c,
		objects: []fyne.CanvasObject{
			c.bg,
			c.coverBg,
			c.cover,
			c.coverText,
			c.coverTitle,
			c.dot,
			c.download,
			c.transport,
			c.titleLine1,
			c.titleLine2,
			c.hotCount,
			c.friendCount,
			c.mineCount,
			c.progressBars,
		},
	}
}

func (r *bookCardRenderer) Layout(size fyne.Size) {
	c := r.card
	c.bg.Resize(size)
	c.bg.Move(fyne.NewPos(0, 0))

	coverX := (size.Width - cardCoverWidth) / 2
	coverY := cardTopPad
	c.coverBg.Resize(fyne.NewSize(cardCoverWidth, cardCoverHeight))
	c.coverBg.Move(fyne.NewPos(coverX, coverY))
	c.cover.Resize(fyne.NewSize(cardCoverWidth, cardCoverHeight))
	c.cover.Move(fyne.NewPos(coverX, coverY))

	c.coverText.Resize(fyne.NewSize(cardCoverWidth, 38))
	c.coverText.Move(fyne.NewPos(coverX, coverY+cardPlaceholderTop))
	c.coverTitle.Resize(fyne.NewSize(cardCoverWidth, 14))
	c.coverTitle.Move(fyne.NewPos(coverX, coverY+cardPlaceholderSub))

	badgeX := coverX + cardCoverWidth - coverBadgeSize - cardBadgeInset
	badgeY := coverY + cardBadgeInset
	c.dot.Resize(fyne.NewSize(dotHitSize, dotHitSize))
	c.dot.Move(fyne.NewPos(badgeX, badgeY))
	c.download.Resize(fyne.NewSize(coverBadgeSize, coverBadgeSize))
	c.download.Move(fyne.NewPos(badgeX, badgeY))
	c.transport.Resize(fyne.NewSize(coverBadgeSize, coverBadgeSize))
	c.transport.Move(fyne.NewPos(badgeX, coverY+cardCoverHeight-coverBadgeSize-cardBadgeInset))

	titleX := (size.Width - cardTitleWidth) / 2
	titleY := coverY + cardCoverHeight + cardTitleGap
	c.titleLine1.Resize(fyne.NewSize(cardTitleWidth, cardTitleLineH))
	c.titleLine1.Move(fyne.NewPos(titleX, titleY))
	c.titleLine2.Resize(fyne.NewSize(cardTitleWidth, cardTitleLineH))
	c.titleLine2.Move(fyne.NewPos(titleX, titleY+cardTitleLineH))

	countY := titleY + cardTitleBlock + cardCountGapY
	w1 := c.hotCount.MinSize().Width
	w2 := c.friendCount.MinSize().Width
	w3 := c.mineCount.MinSize().Width
	total := w1 + w2 + w3 + cardCountGapX*2
	start := (size.Width - total) / 2
	if start < 0 {
		start = 0
	}
	c.hotCount.Resize(fyne.NewSize(w1, cardCountHeight))
	c.hotCount.Move(fyne.NewPos(start, countY))
	c.friendCount.Resize(fyne.NewSize(w2, cardCountHeight))
	c.friendCount.Move(fyne.NewPos(start+w1+cardCountGapX, countY))
	c.mineCount.Resize(fyne.NewSize(w3, cardCountHeight))
	c.mineCount.Move(fyne.NewPos(start+w1+w2+cardCountGapX*2, countY))

	// Two stacked progress rows sit below the count row: WeRead (remote) on
	// top, Kindle (local) below. The 9px labels make the source explicit even
	// though both rows share the same track width.
	progressWidth := cardTitleWidth
	progressX := (size.Width - progressWidth) / 2
	progressY := countY + cardCountHeight + 2
	c.progressBars.Resize(fyne.NewSize(progressWidth, progressBarHeight))
	c.progressBars.Move(fyne.NewPos(progressX, progressY))
}

func (r *bookCardRenderer) MinSize() fyne.Size {
	return fyne.NewSize(cardMinWidth, cardMinHeight)
}

func (r *bookCardRenderer) Refresh() {
	for _, obj := range r.objects {
		obj.Refresh()
	}
	// Count text can grow after a sync ("我9" -> "我99+"); re-run the fixed
	// layout so the centered action row keeps its new width.
	if size := r.card.Size(); size.Width > 0 && size.Height > 0 {
		r.Layout(size)
	}
}

func (r *bookCardRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *bookCardRenderer) Destroy() {}

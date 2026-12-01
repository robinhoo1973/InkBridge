package gui

import (
	"fmt"
	"image"
	"image/color"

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
	ui          *ui
	book        *model.Book
	cover       *canvas.Image
	coverBg     *canvas.Rectangle
	coverText   *canvas.Text
	coverTitle  *canvas.Text
	placeholder fyne.CanvasObject
	dotOverlay  *fyne.Container
	bg          *canvas.Rectangle
	title       *widget.Label
	kindle      *iconAction
	cloudPublic *countBadge
	cloudMine   *countBadge
	localPublic *countBadge
	localMine   *countBadge
	content     fyne.CanvasObject
	selected    bool
}

func newBookCard(u *ui, b *model.Book) *bookCard {
	c := &bookCard{ui: u, book: b}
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
	dot := container.NewGridWrap(fyne.NewSize(14, 14), newDotButton(hex("#ef4444"), func() { u.forceUpdate(b) }))
	c.dotOverlay = container.NewVBox(
		container.NewPadded(container.NewHBox(layout.NewSpacer(), dot)),
		layout.NewSpacer(),
	)
	if !needsUpdate(b) {
		c.dotOverlay.Hide()
	}
	coverBox := container.NewStack(c.placeholder, c.cover, c.dotOverlay)

	c.title = widget.NewLabel(cardTitle(b.Title))
	c.title.Alignment = fyne.TextAlignCenter
	// Card titles are already measured into at most two lines. Disable Fyne's
	// extra wrapping so a long CJK title cannot grow to a third line and push
	// the action row out of the card.
	c.title.Wrapping = fyne.TextWrapOff
	titleBox := container.NewCenter(container.NewGridWrap(fyne.NewSize(130, 42), c.title))

	c.kindle = newImageAction(cardIcon("kindle", true), cardIcon("kindle", false),
		b.Shelf != "", hex("#f59e0b"), func() { u.toggleKindle(b) })

	publicColor := color.NRGBA{R: 0x0e, G: 0xa5, B: 0xe9, A: 0xff}
	mineColor := color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	badgeTap := func() { u.showNotes(b) }
	c.cloudPublic = newCountBadge(countIcon("cloud", publicColor), publicColor, badgeCount("友", b.PublicNotes), badgeTap)
	c.cloudMine = newCountBadge(countIcon("cloud", mineColor), mineColor, badgeCount("我", b.WereadNotes), badgeTap)
	c.localPublic = newCountBadge(countIcon("storage", publicColor), publicColor, badgeCount("友", b.LocalPublicNotes), badgeTap)
	c.localMine = newCountBadge(countIcon("storage", mineColor), mineColor, badgeCount("我", b.LocalNotes), badgeTap)
	badges := container.NewGridWithColumns(2, c.cloudPublic, c.cloudMine, c.localPublic, c.localMine)
	downloads := container.NewHBox(c.kindle)
	actions := container.NewHBox(downloads, layout.NewSpacer(), badges)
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

// needsUpdate shows the red cover dot. Blue local-only surplus never reaches
// the cover: it is shown on the local badge instead.
func needsUpdate(b *model.Book) bool {
	return b != nil && (b.Stale || b.Status == "有更新" ||
		b.PublicNotes != b.LocalPublicNotes || b.WereadNotes > b.LocalNotes)
}

func mineCloudMore(b *model.Book) bool { return b.WereadNotes > b.LocalNotes }
func mineLocalMore(b *model.Book) bool { return b.LocalNotes > b.WereadNotes }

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

// Tapped implements fyne.Tappable.
func (c *bookCard) Tapped(_ *fyne.PointEvent) {
	c.ui.selectBook(c.book)
}

func (c *bookCard) showCover(img image.Image) {
	c.cover.Image = img
	c.cover.Show()
	c.cover.Refresh()
	c.placeholder.Hide()
}

func (c *bookCard) applyTheme() {
	c.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	c.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	if c.selected {
		c.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	}
	c.bg.Refresh()
	if c.coverBg != nil {
		if !c.ui.dark {
			if c.book.InWeRead {
				c.coverBg.FillColor = hex("#dbeafe")
			} else {
				c.coverBg.FillColor = hex("#f3f4f6")
			}
			c.coverText.Color = hex("#64748b")
			c.coverTitle.Color = hex("#64748b")
		} else {
			c.coverBg.FillColor = hex("#1e3a8a")
			c.coverText.Color = color.White
			c.coverTitle.Color = theme.Color(theme.ColorNameDisabled)
		}
		c.coverBg.Refresh()
		c.coverText.Refresh()
		c.coverTitle.Refresh()
	}
	c.kindle.applyTheme()
}

func (c *bookCard) refreshCounts() {
	c.cloudPublic.SetText(badgeCount("友", c.book.PublicNotes))
	c.cloudMine.SetText(badgeCount("我", c.book.WereadNotes))
	c.localPublic.SetText(badgeCount("友", c.book.LocalPublicNotes))
	c.localMine.SetText(badgeCount("我", c.book.LocalNotes))
	red := color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	blue := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	c.cloudPublic.SetDot(red, c.book.PublicNotes != c.book.LocalPublicNotes)
	c.localPublic.SetDot(color.Transparent, false)
	c.cloudMine.SetDot(red, mineCloudMore(c.book))
	c.localMine.SetDot(blue, mineLocalMore(c.book))
	if needsUpdate(c.book) {
		c.dotOverlay.Show()
	} else {
		c.dotOverlay.Hide()
	}
}

func (c *bookCard) setSelected(selected bool) {
	c.selected = selected
	if selected {
		c.bg.StrokeWidth = 2
		c.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	} else {
		c.bg.StrokeWidth = 1
		c.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	}
	c.bg.Refresh()
}

// MouseIn implements desktop.Hoverable.
func (c *bookCard) MouseIn(*desktop.MouseEvent) {
	if !c.selected {
		c.bg.FillColor = theme.Color(theme.ColorNameHover)
		c.bg.Refresh()
	}
}

// MouseMoved implements desktop.Hoverable.
func (c *bookCard) MouseMoved(*desktop.MouseEvent) {}

// MouseOut implements desktop.Hoverable.
func (c *bookCard) MouseOut() {
	c.applyTheme()
}

// Cursor implements desktop.Cursorable.
func (c *bookCard) Cursor() desktop.Cursor { return desktop.PointerCursor }

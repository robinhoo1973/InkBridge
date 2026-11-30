package gui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// bookCard is a tappable cover card used by the catalog grid.
type bookCard struct {
	widget.BaseWidget
	ui       *ui
	book     *model.Book
	cover    *canvas.Image
	bg       *canvas.Rectangle
	content  fyne.CanvasObject
	selected bool
}

func newBookCard(u *ui, b *model.Book) *bookCard {
	c := &bookCard{ui: u, book: b}
	c.bg = canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	c.bg.CornerRadius = 8
	c.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	c.bg.StrokeWidth = 0

	c.cover = canvas.NewImageFromResource(theme.DocumentIcon())
	c.cover.FillMode = canvas.ImageFillContain
	c.cover.SetMinSize(fyne.NewSize(142, 190))
	c.cover.CornerRadius = 4

	title := widget.NewLabel(b.Title)
	title.Truncation = fyne.TextTruncateEllipsis
	title.TextStyle = fyne.TextStyle{Bold: true}
	author := widget.NewLabel(b.Author)
	author.Truncation = fyne.TextTruncateEllipsis
	author.TextStyle = fyne.TextStyle{Italic: true}
	ko := widget.NewButtonWithIcon("", theme.DownloadIcon(), func() { u.toggleKO(b) })
	ko.Importance = widget.MediumImportance
	if b.OnKOReader {
		ko.Importance = widget.HighImportance
	}
	kindle := widget.NewButtonWithIcon("", theme.UploadIcon(), func() { u.toggleKindle(b) })
	kindle.Importance = widget.MediumImportance
	if b.Shelf != "" && !b.Stale {
		kindle.Importance = widget.HighImportance
	}
	notes := widget.NewButtonWithIcon("", theme.MailSendIcon(), func() { u.toggleNotes(b) })
	notes.Importance = widget.MediumImportance
	if len(b.NewNotes) > 0 {
		notes.Importance = widget.HighImportance
	}
	if len(b.NewNotes) == 0 {
		notes.Disable()
	}
	actions := container.NewGridWithColumns(3, ko, kindle, notes)
	status := widget.NewLabel(b.Status)
	status.Alignment = fyne.TextAlignCenter
	status.Truncation = fyne.TextTruncateEllipsis

	inner := container.NewVBox(c.cover, title, author, actions, status)
	c.content = container.NewStack(c.bg, container.NewPadded(inner))
	c.ExtendBaseWidget(c)
	return c
}

func mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "·"
}

// CreateRenderer implements fyne.Widget.
func (c *bookCard) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(c.content)
}

// Tapped implements fyne.Tappable.
func (c *bookCard) Tapped(_ *fyne.PointEvent) {
	c.ui.selectBook(c.book)
}

func (c *bookCard) applyTheme() {
	c.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	c.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	c.bg.Refresh()
}

func (c *bookCard) setSelected(selected bool) {
	c.selected = selected
	if selected {
		c.bg.StrokeWidth = 2
	} else {
		c.bg.StrokeWidth = 0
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

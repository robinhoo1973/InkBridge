package gui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// chip is a compact filled status label, matching the Python status chips.
type chip struct {
	widget.BaseWidget
	bg      *canvas.Rectangle
	text    *canvas.Text
	content fyne.CanvasObject
	onTap   func()
}

func newChip(label string, fill color.Color, onTap func()) *chip {
	c := &chip{onTap: onTap}
	c.bg = canvas.NewRectangle(fill)
	c.bg.CornerRadius = 6
	c.text = canvas.NewText(label, color.White)
	c.text.TextSize = 12
	c.text.TextStyle = fyne.TextStyle{Bold: true}
	c.text.Alignment = fyne.TextAlignCenter
	c.content = container.NewStack(c.bg, container.NewCenter(c.text))
	c.ExtendBaseWidget(c)
	c.resizeToText()
	return c
}

func (c *chip) resizeToText() {
	size := c.text.MinSize()
	c.bg.SetMinSize(fyne.NewSize(size.Width+16, size.Height+4))
}

func (c *chip) Reserve(label string) {
	probe := canvas.NewText(label, color.White)
	probe.TextSize = c.text.TextSize
	probe.TextStyle = c.text.TextStyle
	size := probe.MinSize()
	min := fyne.NewSize(size.Width+16, size.Height+4)
	if min.Width > c.bg.MinSize().Width {
		c.bg.SetMinSize(min)
		c.Resize(min)
		c.Refresh()
	}
}

func (c *chip) Set(label string, fill color.Color) {
	c.text.Text = label
	c.bg.FillColor = fill
	c.resizeToText()
	c.text.Refresh()
	c.bg.Refresh()
	c.Refresh()
}

func (c *chip) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(c.content)
}

func (c *chip) Tapped(*fyne.PointEvent) {
	if c.onTap != nil {
		c.onTap()
	}
}

func (c *chip) Cursor() desktop.Cursor {
	if c.onTap != nil {
		return desktop.PointerCursor
	}
	return desktop.DefaultCursor
}

// iconAction is a compact colored action badge for the cover cards.
type iconAction struct {
	widget.BaseWidget
	bg          *canvas.Rectangle
	text        *canvas.Text
	img         *canvas.Image
	activeRes   fyne.Resource
	idleRes     fyne.Resource
	content     fyne.CanvasObject
	onTap       func()
	active      bool
	activeColor color.Color
}

func newIconAction(label string, active bool, activeColor color.Color, onTap func()) *iconAction {
	a := &iconAction{onTap: onTap, active: active, activeColor: activeColor}
	a.bg = canvas.NewRectangle(color.Transparent)
	a.bg.CornerRadius = 6
	a.bg.SetMinSize(fyne.NewSize(24, 24))
	a.text = canvas.NewText(label, color.White)
	a.text.TextSize = 12
	a.text.TextStyle = fyne.TextStyle{Bold: true}
	a.text.Alignment = fyne.TextAlignCenter
	a.content = container.NewStack(a.bg, container.NewCenter(a.text))
	a.ExtendBaseWidget(a)
	a.applyTheme()
	return a
}

func newImageAction(activeRes, idleRes fyne.Resource, active bool, activeColor color.Color, onTap func()) *iconAction {
	a := &iconAction{
		onTap: onTap, active: active, activeColor: activeColor,
		activeRes: activeRes, idleRes: idleRes,
	}
	a.bg = canvas.NewRectangle(color.Transparent)
	a.bg.CornerRadius = 6
	a.bg.SetMinSize(fyne.NewSize(24, 24))
	a.img = canvas.NewImageFromResource(idleRes)
	a.img.FillMode = canvas.ImageFillContain
	a.img.SetMinSize(fyne.NewSize(18, 18))
	a.content = container.NewStack(a.bg, container.NewCenter(a.img))
	a.ExtendBaseWidget(a)
	a.applyTheme()
	return a
}

func (a *iconAction) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(a.content)
}

func (a *iconAction) applyTheme() {
	fill := theme.Color(theme.ColorNameDisabled)
	if a.active {
		fill = a.activeColor
	}
	a.bg.FillColor = fill
	if a.img != nil {
		res := a.idleRes
		if a.active {
			res = a.activeRes
		}
		if res != nil && a.img.Resource != res {
			a.img.Resource = res
			a.img.Refresh()
		}
	}
	a.bg.Refresh()
}

func (a *iconAction) SetActive(active bool) {
	if a.active == active {
		return
	}
	a.active = active
	a.applyTheme()
}

func (a *iconAction) Tapped(*fyne.PointEvent) {
	if a.onTap != nil {
		a.onTap()
	}
}

func (a *iconAction) Cursor() desktop.Cursor {
	return desktop.PointerCursor
}

// tapLabel is a text-only card action, matching the Python notes/sync labels.
type tapLabel struct {
	widget.BaseWidget
	text  *canvas.Text
	onTap func()
}

func newTapLabel(label string, fill color.Color, onTap func()) *tapLabel {
	t := &tapLabel{onTap: onTap}
	t.text = canvas.NewText(label, fill)
	t.text.TextSize = 11
	t.text.Alignment = fyne.TextAlignCenter
	t.ExtendBaseWidget(t)
	return t
}

func (t *tapLabel) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(t.text)
}

func (t *tapLabel) SetColor(fill color.Color) {
	t.text.Color = fill
	t.text.Refresh()
}

func (t *tapLabel) Tapped(*fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}

func (t *tapLabel) Cursor() desktop.Cursor {
	if t.onTap != nil {
		return desktop.PointerCursor
	}
	return desktop.DefaultCursor
}

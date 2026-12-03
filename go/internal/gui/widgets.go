package gui

import (
	"fmt"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// chip is a compact filled status label with an optional status glyph.
type chip struct {
	widget.BaseWidget
	kind      string
	bg        *canvas.Rectangle
	text      *canvas.Text
	icon      *canvas.Image
	content   fyne.CanvasObject
	onTap     func()
	fill      color.Color
	reservedW float32

	blinkMu   sync.Mutex
	blinkStop chan struct{}
	blinking  atomic.Bool
}

func newChip(kind, label string, fill color.Color, onTap func()) *chip {
	c := &chip{kind: kind, onTap: onTap, fill: fill}
	c.bg = canvas.NewRectangle(fill)
	c.bg.CornerRadius = 6
	c.text = canvas.NewText(label, color.White)
	c.text.TextSize = 12
	c.text.TextStyle = fyne.TextStyle{Bold: true}
	c.text.Alignment = fyne.TextAlignCenter
	c.icon = canvas.NewImageFromResource(statusIcon(kind))
	c.icon.FillMode = canvas.ImageFillContain
	c.icon.SetMinSize(fyne.NewSize(16, 16))
	if kind == "" {
		c.icon.Hide()
	}
	row := container.NewHBox(c.icon, c.text)
	c.content = container.NewStack(c.bg, container.NewCenter(row))
	c.ExtendBaseWidget(c)
	c.resizeToText()
	return c
}

func (c *chip) glyphWidth() float32 {
	if c.kind == "" {
		return 0
	}
	return 16 + 4
}

func (c *chip) resizeToText() {
	size := c.text.MinSize()
	w := size.Width + c.glyphWidth() + 16
	if w < c.reservedW {
		w = c.reservedW
	}
	c.bg.SetMinSize(fyne.NewSize(w, size.Height+4))
}

func (c *chip) Reserve(label string) {
	probe := canvas.NewText(label, color.White)
	probe.TextSize = c.text.TextSize
	probe.TextStyle = c.text.TextStyle
	size := probe.MinSize()
	minW := size.Width + c.glyphWidth() + 16
	if minW > c.reservedW {
		c.reservedW = minW
		c.Resize(fyne.NewSize(minW, size.Height+4))
		c.Refresh()
	}
	c.resizeToText()
}

// Set changes the label and state color. It always stops a running pulse;
// SetStatus restarts it for the connecting state.
func (c *chip) Set(label string, fill color.Color) {
	c.stopBlink()
	c.text.Text = label
	c.fill = fill
	c.bg.FillColor = fill
	c.text.Color = color.White
	if c.icon != nil {
		c.icon.Translucency = 0
	}
	c.resizeToText()
	c.text.Refresh()
	c.bg.Refresh()
	c.Refresh()
}

// SetStatus sets a status and starts a short pulse while a connection is
// being established. The pulse alternates the chip between full and dim.
func (c *chip) SetStatus(label string, fill color.Color, connecting bool) {
	c.Set(label, fill)
	if connecting {
		c.startBlink()
	}
}

func (c *chip) startBlink() {
	c.blinkMu.Lock()
	defer c.blinkMu.Unlock()
	if c.blinkStop != nil {
		return
	}
	stop := make(chan struct{})
	c.blinkStop = stop
	c.blinking.Store(true)
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		on := false
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				on = !on
				fyne.Do(func() {
					if !c.blinking.Load() {
						return
					}
					c.applyBlink(on)
				})
			}
		}
	}()
}

func (c *chip) stopBlink() {
	c.blinking.Store(false)
	c.blinkMu.Lock()
	if c.blinkStop != nil {
		close(c.blinkStop)
		c.blinkStop = nil
	}
	c.blinkMu.Unlock()
	c.applyBlink(true)
}

func (c *chip) applyBlink(dim bool) {
	base := c.fill
	if base == nil {
		base = color.White
	}
	if dim {
		n := nrgba(base)
		n.A = 0x66
		c.bg.FillColor = n
		c.text.Color = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x88}
		if c.icon != nil {
			c.icon.Translucency = 0.55
		}
	} else {
		c.bg.FillColor = base
		c.text.Color = color.White
		if c.icon != nil {
			c.icon.Translucency = 0
		}
	}
	c.bg.Refresh()
	c.text.Refresh()
	if c.icon != nil {
		c.icon.Refresh()
	}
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
	a11y        string
	tip         hoverTip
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
	a.tip.click()
	if a.onTap != nil {
		a.onTap()
	}
}

// MouseIn implements desktop.Hoverable.
func (a *iconAction) MouseIn(ev *desktop.MouseEvent) { a.tip.in(ev) }

// MouseMoved implements desktop.Hoverable.
func (a *iconAction) MouseMoved(ev *desktop.MouseEvent) { a.tip.move(ev) }

// MouseOut implements desktop.Hoverable.
func (a *iconAction) MouseOut() { a.tip.out() }

func (a *iconAction) Cursor() desktop.Cursor {
	return desktop.PointerCursor
}

func (a *iconAction) AccessibilityLabel() string {
	if a.a11y != "" {
		return a.a11y
	}
	return "书目操作"
}

func (a *iconAction) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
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

func (t *tapLabel) SetText(text string) {
	t.text.Text = text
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

// doubleTapArea is an invisible surface that forwards double clicks. The
// status bar uses it so double-clicking the status text opens the detailed
// download queue without adding another visible control.
type doubleTapArea struct {
	widget.BaseWidget
	onDouble func()
}

func newDoubleTapArea(onDouble func()) *doubleTapArea {
	d := &doubleTapArea{onDouble: onDouble}
	d.ExtendBaseWidget(d)
	return d
}

func (d *doubleTapArea) CreateRenderer() fyne.WidgetRenderer {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(1, 18))
	return widget.NewSimpleRenderer(r)
}

func (d *doubleTapArea) DoubleTapped(*fyne.PointEvent) {
	if d.onDouble != nil {
		d.onDouble()
	}
}

func (d *doubleTapArea) Cursor() desktop.Cursor { return desktop.PointerCursor }

// dotButton is a small tappable status dot. It is deliberately not a themed
// button so the cover badge stays compact.
type dotButton struct {
	widget.BaseWidget
	circle *canvas.Circle
	onTap  func()
	a11y   string
	tip    hoverTip
}

func newDotButton(fill color.Color, onTap func()) *dotButton {
	d := &dotButton{circle: canvas.NewCircle(fill), onTap: onTap}
	d.ExtendBaseWidget(d)
	return d
}

func (d *dotButton) CreateRenderer() fyne.WidgetRenderer {
	return &dotRenderer{circle: d.circle, objects: []fyne.CanvasObject{d.circle}}
}

func (d *dotButton) Tapped(*fyne.PointEvent) {
	d.tip.click()
	if d.onTap != nil {
		d.onTap()
	}
}

// MouseIn implements desktop.Hoverable.
func (d *dotButton) MouseIn(ev *desktop.MouseEvent) { d.tip.in(ev) }

// MouseMoved implements desktop.Hoverable.
func (d *dotButton) MouseMoved(ev *desktop.MouseEvent) { d.tip.move(ev) }

// MouseOut implements desktop.Hoverable.
func (d *dotButton) MouseOut() { d.tip.out() }

func (d *dotButton) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (d *dotButton) AccessibilityLabel() string {
	if d.a11y != "" {
		return d.a11y
	}
	return "有更新，点击更新"
}

func (d *dotButton) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

type dotRenderer struct {
	circle  *canvas.Circle
	objects []fyne.CanvasObject
}

const (
	// The cover update dot is visibly larger than a status dot: its center is
	// pinned to the cover's top-right corner, so half of it sits outside the
	// cover. dotHitSize is the tappable square, dotVisualDim the circle.
	dotHitSize   = 28
	dotVisualDim = 20
)

func (r *dotRenderer) Layout(size fyne.Size) {
	r.circle.Resize(fyne.NewSize(dotVisualDim, dotVisualDim))
	r.circle.Move(fyne.NewPos((size.Width-dotVisualDim)/2, (size.Height-dotVisualDim)/2))
}

func (r *dotRenderer) MinSize() fyne.Size { return fyne.NewSize(dotHitSize, dotHitSize) }

func (r *dotRenderer) Refresh() { r.circle.Refresh() }

func (r *dotRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *dotRenderer) Destroy() {}

// countBadge is one of the card count indicators: a friend/own glyph followed
// by a compact number and an optional red/blue state dot. The 24px height is
// the hit area; the glyph stays small so the 148px card still fits.
type countBadge struct {
	widget.BaseWidget
	kind  string
	icon  *canvas.Image
	text  *canvas.Text
	dot   *canvas.Circle
	onTap func()
	tip   hoverTip
}

const (
	countBadgeHeight  = 24
	countBadgeIcon    = 13
	countBadgeDot     = 7
	countBadgeGutter  = 8
	countBadgeLeftPad = 14
)

func newCountBadge(kind string, fill color.Color, label string, onTap func()) *countBadge {
	b := &countBadge{onTap: onTap, kind: kind}
	b.icon = canvas.NewImageFromResource(countIcon(kind, nrgba(fill)))
	b.icon.FillMode = canvas.ImageFillContain
	b.icon.SetMinSize(fyne.NewSize(countBadgeIcon, countBadgeIcon))
	b.text = canvas.NewText(label, fill)
	b.text.TextSize = 11
	b.text.TextStyle = fyne.TextStyle{Bold: true}
	b.text.Alignment = fyne.TextAlignLeading
	b.dot = canvas.NewCircle(color.Transparent)
	b.dot.Hide()
	b.ExtendBaseWidget(b)
	return b
}

func nrgba(c color.Color) color.NRGBA {
	return color.NRGBAModel.Convert(c).(color.NRGBA)
}

// SetAccent keeps the badge readable after a theme switch: it updates both the
// number and the freshly rendered glyph, since countIcon caches per color.
func (b *countBadge) SetAccent(fill color.Color) {
	b.text.Color = fill
	b.text.Refresh()
	if res := countIcon(b.kind, nrgba(fill)); res != nil {
		b.icon.Resource = res
		b.icon.Refresh()
	}
}

func (b *countBadge) CreateRenderer() fyne.WidgetRenderer {
	return &countBadgeRenderer{badge: b, objects: []fyne.CanvasObject{b.icon, b.text, b.dot}}
}

func (b *countBadge) SetText(text string) {
	b.text.Text = text
	b.text.Refresh()
}

// SetDot shows a small state dot. A cloud surplus uses red; a local-only
// surplus uses blue.
func (b *countBadge) SetDot(fill color.Color, visible bool) {
	if visible {
		b.dot.FillColor = fill
		b.dot.Show()
		b.dot.Refresh()
	} else {
		b.dot.Hide()
	}
}

func (b *countBadge) Tapped(*fyne.PointEvent) {
	b.tip.click()
	if b.onTap != nil {
		b.onTap()
	}
}

// MouseIn implements desktop.Hoverable.
func (b *countBadge) MouseIn(ev *desktop.MouseEvent) { b.tip.in(ev) }

// MouseMoved implements desktop.Hoverable.
func (b *countBadge) MouseMoved(ev *desktop.MouseEvent) { b.tip.move(ev) }

// MouseOut implements desktop.Hoverable.
func (b *countBadge) MouseOut() { b.tip.out() }

func (b *countBadge) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (b *countBadge) AccessibilityLabel() string {
	name := "书友公开内容"
	if b.kind == "own" {
		name = "我的笔记"
	}
	return fmt.Sprintf("%s %s", name, b.text.Text)
}

func (b *countBadge) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

type countBadgeRenderer struct {
	badge   *countBadge
	objects []fyne.CanvasObject
}

func (r *countBadgeRenderer) Layout(size fyne.Size) {
	r.badge.icon.Move(fyne.NewPos(0, (size.Height-countBadgeIcon)/2))
	r.badge.icon.Resize(fyne.NewSize(countBadgeIcon, countBadgeIcon))
	textHeight := r.badge.text.MinSize().Height
	r.badge.text.Move(fyne.NewPos(countBadgeLeftPad, (size.Height-textHeight)/2))
	r.badge.text.Resize(fyne.NewSize(size.Width-countBadgeLeftPad-countBadgeGutter, textHeight))
	r.badge.dot.Move(fyne.NewPos(size.Width-countBadgeGutter, (size.Height-countBadgeDot)/2))
	r.badge.dot.Resize(fyne.NewSize(countBadgeDot, countBadgeDot))
}

func (r *countBadgeRenderer) MinSize() fyne.Size {
	w := fyne.MeasureText(r.badge.text.Text, r.badge.text.TextSize, r.badge.text.TextStyle).Width
	return fyne.NewSize(countBadgeLeftPad+w+countBadgeGutter, countBadgeHeight)
}

func (r *countBadgeRenderer) Refresh() {
	r.badge.icon.Refresh()
	r.badge.text.Refresh()
	r.badge.dot.Refresh()
}

func (r *countBadgeRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *countBadgeRenderer) Destroy() {}

// avatarButton is a compact tappable account avatar for the title bar.
type avatarButton struct {
	widget.BaseWidget
	img   *canvas.Image
	onTap func()
}

func newAvatarButton(onTap func()) *avatarButton {
	b := &avatarButton{onTap: onTap}
	b.img = canvas.NewImageFromResource(theme.AccountIcon())
	b.img.FillMode = canvas.ImageFillContain
	b.img.SetMinSize(fyne.NewSize(32, 32))
	b.img.CornerRadius = 16
	b.ExtendBaseWidget(b)
	return b
}

func (b *avatarButton) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(b.img)
}

func (b *avatarButton) SetImage(img image.Image) {
	b.img.Resource = nil
	b.img.Image = img
	b.img.Show()
	b.img.Refresh()
}

func (b *avatarButton) Reset() {
	b.img.Resource = theme.AccountIcon()
	b.img.Image = nil
	b.img.Show()
	b.img.Refresh()
}

func (b *avatarButton) Tapped(*fyne.PointEvent) {
	if b.onTap != nil {
		b.onTap()
	}
}

func (b *avatarButton) Cursor() desktop.Cursor { return desktop.PointerCursor }

// coverActionBadge is the iOS-style circular action shown inside the cover's
// top-right corner: download when no AZW3 exists, or delete in edit mode.
type coverActionBadge struct {
	widget.BaseWidget
	circle *canvas.Circle
	glyph  *canvas.Text
	onTap  func()
	a11y   string
	tip    hoverTip
}

func newCoverActionBadge(glyph string, fill color.Color, onTap func()) *coverActionBadge {
	b := &coverActionBadge{
		circle: canvas.NewCircle(fill),
		glyph:  canvas.NewText(glyph, color.White),
		onTap:  onTap,
	}
	b.glyph.TextSize = 17
	b.glyph.TextStyle = fyne.TextStyle{Bold: true}
	b.glyph.Alignment = fyne.TextAlignCenter
	b.ExtendBaseWidget(b)
	return b
}

func (b *coverActionBadge) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewStack(b.circle, container.NewCenter(b.glyph)))
}

func (b *coverActionBadge) Tapped(*fyne.PointEvent) {
	b.tip.click()
	if b.onTap != nil {
		b.onTap()
	}
}

func (b *coverActionBadge) MouseIn(ev *desktop.MouseEvent)    { b.tip.in(ev) }
func (b *coverActionBadge) MouseMoved(ev *desktop.MouseEvent) { b.tip.move(ev) }
func (b *coverActionBadge) MouseOut()                         { b.tip.out() }
func (b *coverActionBadge) Cursor() desktop.Cursor            { return desktop.PointerCursor }

func (b *coverActionBadge) AccessibilityLabel() string {
	if b.a11y != "" {
		return b.a11y
	}
	return "封面操作"
}

func (b *coverActionBadge) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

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

type chipState int

const (
	chipOff chipState = iota
	chipOn
	chipBusy
	chipError
)

// chip is an icon-only status tile. The old text label is kept only as the
// accessibility/tooltip label; the saturated glyph and its soft tint carry
// the state visually.
type chip struct {
	widget.BaseWidget
	kind    string
	state   chipState
	bg      *canvas.Rectangle
	icon    *canvas.Image
	badgeBg *canvas.Circle
	badge   *canvas.Text
	content fyne.CanvasObject
	onTap   func()
	fill    color.Color
	label   string
	tip     hoverTip
	focused bool

	blinkMu   sync.Mutex
	blinkStop chan struct{}
	blinking  atomic.Bool
}

const chipDim = 30

func newChip(kind, label string, fill color.Color, onTap func()) *chip {
	c := &chip{kind: kind, onTap: onTap, fill: fill, label: label}
	c.bg = canvas.NewRectangle(chipTint(fill, chipOff))
	c.bg.CornerRadius = 8
	c.bg.SetMinSize(fyne.NewSize(chipDim, chipDim))
	c.icon = canvas.NewImageFromResource(statusIcon(kind, nrgba(fill)))
	c.icon.FillMode = canvas.ImageFillContain
	c.icon.SetMinSize(fyne.NewSize(20, 20))
	if kind == "" {
		c.icon.Hide()
	}
	// Keep the visual tile 30px but the hit target 36px, as recommended by
	// the design review; the extra ring is transparent.
	hit := canvas.NewRectangle(color.Transparent)
	hit.SetMinSize(fyne.NewSize(36, 36))
	c.badgeBg = canvas.NewCircle(hex("#0f172a"))
	c.badge = canvas.NewText(chipBadge(chipOff), color.White)
	c.badge.TextSize = 9
	c.badge.TextStyle = fyne.TextStyle{Bold: true}
	c.badge.Alignment = fyne.TextAlignCenter
	content := container.NewWithoutLayout(hit, c.bg, c.icon, c.badgeBg, c.badge)
	content.Layout = chipLayout{}
	c.content = content
	c.ExtendBaseWidget(c)
	return c
}

// chipBadge adds a non-color shape for each state. Color alone fails WCAG
// 1.4.1 for color-blind users; the tiny corner mark is the redundant channel.
func chipBadge(state chipState) string {
	switch state {
	case chipOn:
		return "✓"
	case chipBusy:
		return "…"
	case chipError:
		return "!"
	default:
		return "–"
	}
}

type chipLayout struct{}

func (chipLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) != 5 {
		return
	}
	hit, bg, icon, badgeBg, badge := objects[0], objects[1], objects[2], objects[3], objects[4]
	hit.Resize(size)
	hit.Move(fyne.NewPos(0, 0))
	tileX := (size.Width - chipDim) / 2
	tileY := (size.Height - chipDim) / 2
	bg.Resize(fyne.NewSize(chipDim, chipDim))
	bg.Move(fyne.NewPos(tileX, tileY))
	icon.Resize(fyne.NewSize(20, 20))
	icon.Move(fyne.NewPos(tileX+(chipDim-20)/2, tileY+(chipDim-20)/2))
	badgeBg.Resize(fyne.NewSize(12, 12))
	badgeBg.Move(fyne.NewPos(tileX+chipDim-12, tileY+chipDim-12))
	badge.Resize(fyne.NewSize(12, 12))
	badge.Move(fyne.NewPos(tileX+chipDim-12, tileY+chipDim-13))
}

func (chipLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(36, 36) }

// chipTint keeps the state color recognizable while letting the glyph stay
// the dominant, saturated element. Off is nearly transparent so a connected
// tile visibly "lights up" instead of looking like a disabled button.
func chipTint(fill color.Color, state chipState) color.Color {
	n := nrgba(fill)
	switch state {
	case chipOn:
		n.A = 0x38
	case chipBusy:
		n.A = 0x2e
	case chipError:
		n.A = 0x28
	default:
		n.A = 0x14
	}
	return n
}

// Reserve is kept for the previous text-chip call sites; icon chips have a
// fixed size and do not need label-width reservation.
func (c *chip) Reserve(string) {}

// Set changes the accessible label and state color for an ordinary connected
// state.
func (c *chip) Set(label string, fill color.Color) {
	c.SetStatus(label, fill, chipOn)
}

// SetStatus sets a status and starts a short pulse while a connection is
// being established. It always stops an earlier pulse first.
func (c *chip) SetStatus(label string, fill color.Color, state chipState) {
	c.stopBlink()
	c.label = label
	c.state = state
	c.tip.setText(label)
	c.fill = fill
	c.bg.FillColor = chipTint(fill, state)
	if c.badge != nil {
		c.badge.Text = chipBadge(state)
		c.badge.Refresh()
	}
	if c.icon != nil {
		c.icon.Resource = statusIcon(c.kind, nrgba(fill))
		c.icon.Translucency = 0
		c.icon.Refresh()
	}
	c.bg.Refresh()
	c.Refresh()
	if state == chipBusy {
		c.startBlink()
	}
}

func (c *chip) startBlink() {
	if app := fyne.CurrentApp(); app != nil && !app.Settings().ShowAnimations() {
		// The busy badge stays visible; never make motion the only signal.
		return
	}
	c.blinkMu.Lock()
	defer c.blinkMu.Unlock()
	if c.blinkStop != nil {
		return
	}
	stop := make(chan struct{})
	c.blinkStop = stop
	c.blinking.Store(true)
	go func() {
		// 800ms half-cycle = 1.6s breathing; three cycles then hold full so a
		// slow QR login does not blink forever. Kindle starts on the opposite
		// phase when both chips connect at once.
		ticker := time.NewTicker(800 * time.Millisecond)
		defer ticker.Stop()
		on := c.kind == "kindle"
		for tick := 1; ; tick++ {
			select {
			case <-stop:
				return
			case <-ticker.C:
				on = !on
				if tick >= 6 {
					fyne.Do(func() {
						if c.blinking.Load() {
							c.applyBlink(false)
						}
					})
					c.blinking.Store(false)
					c.blinkMu.Lock()
					if c.blinkStop == stop {
						close(stop)
						c.blinkStop = nil
					}
					c.blinkMu.Unlock()
					return
				}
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
	c.applyBlink(false)
}

// applyBlink only moves the glyph opacity; the tinted tile stays stable so
// the titlebar does not flash a large colored block.
func (c *chip) applyBlink(dim bool) {
	if c.icon == nil {
		return
	}
	if dim {
		c.icon.Translucency = 0.55
	} else {
		c.icon.Translucency = 0
	}
	c.icon.Refresh()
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

// MouseIn implements desktop.Hoverable; the text label is no longer visible,
// so the tooltip carries the full state on hover.
func (c *chip) MouseIn(ev *desktop.MouseEvent)    { c.tip.in(ev) }
func (c *chip) MouseMoved(ev *desktop.MouseEvent) { c.tip.move(ev) }
func (c *chip) MouseOut()                         { c.tip.out() }

func (c *chip) AccessibilityLabel() string {
	if c.label != "" {
		return c.label
	}
	switch c.kind {
	case "weread":
		return "微信读书连接状态"
	case "kindle":
		return "Kindle 连接状态"
	default:
		return "状态"
	}
}

func (c *chip) AccessibilityRole() fyne.AccessibleRole {
	if c.onTap != nil {
		return fyne.AccessibleRoleButton
	}
	return fyne.AccessibleRoleText
}

// FocusGained/FocusLost/TypedKey make the clickable login chip reachable by
// keyboard; WCAG 2.1.1 requires an input path that is not pointer-only.
func (c *chip) FocusGained() {
	if c.onTap == nil {
		return
	}
	c.focused = true
	c.bg.StrokeWidth = 2
	c.bg.StrokeColor = theme.Color(theme.ColorNameFocus)
	c.bg.Refresh()
}

func (c *chip) FocusLost() {
	c.focused = false
	c.bg.StrokeWidth = 0
	c.bg.Refresh()
}

func (c *chip) TypedKey(ev *fyne.KeyEvent) {
	if ev == nil || c.onTap == nil {
		return
	}
	switch ev.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		c.onTap()
	}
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
	icon   *canvas.Image
	onTap  func()
	a11y   string
	tip    hoverTip
	fill   color.Color
	busy   bool
	warn   bool
}

func newDotButton(fill color.Color, onTap func()) *dotButton {
	d := &dotButton{circle: canvas.NewCircle(fill), fill: fill, onTap: onTap}
	d.icon = canvas.NewImageFromResource(syncBadgeIcon())
	d.icon.FillMode = canvas.ImageFillContain
	d.ExtendBaseWidget(d)
	return d
}

// setSyncState gives the cover badge three distinct states: normal update,
// queued/running, and partial failure. The busy state is deliberately not a
// color-only signal; its icon changes to an ellipsis.
func (d *dotButton) setSyncState(busy, warn bool) {
	if d.busy == busy && d.warn == warn {
		return
	}
	d.busy, d.warn = busy, warn
	switch {
	case busy:
		d.circle.FillColor = hex("#d97706")
		d.icon.Resource = syncBusyIcon()
		d.a11y = "本书正在同步"
		d.tip.setText("正在同步本书…")
	case warn:
		d.circle.FillColor = hex("#dc2626")
		d.icon.Resource = syncWarnIcon()
		d.a11y = "同步部分失败，点击重试"
		d.tip.setText("同步部分失败：书友内容未拉取，点击重试")
	default:
		d.circle.FillColor = d.fill
		d.icon.Resource = syncBadgeIcon()
		d.a11y = "有更新，点击同步或重建本书"
		d.tip.setText(updateDotHoverText())
	}
	d.circle.Refresh()
	d.icon.Refresh()
	d.Refresh()
}

func (d *dotButton) CreateRenderer() fyne.WidgetRenderer {
	return &dotRenderer{circle: d.circle, icon: d.icon, objects: []fyne.CanvasObject{d.circle, d.icon}}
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
	return "有更新，点击同步"
}

func (d *dotButton) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

type dotRenderer struct {
	circle  *canvas.Circle
	icon    *canvas.Image
	objects []fyne.CanvasObject
}

const (
	// The cover sync badge occupies the same 26px slot as the download/delete
	// badges: inside the cover's top-right corner.
	dotHitSize   = 26
	dotVisualDim = 26
)

func (r *dotRenderer) Layout(size fyne.Size) {
	r.circle.Resize(fyne.NewSize(dotVisualDim, dotVisualDim))
	r.circle.Move(fyne.NewPos(0, 0))
	iconDim := float32(15)
	r.icon.Resize(fyne.NewSize(iconDim, iconDim))
	r.icon.Move(fyne.NewPos((size.Width-iconDim)/2, (size.Height-iconDim)/2))
}

func (r *dotRenderer) MinSize() fyne.Size { return fyne.NewSize(dotHitSize, dotHitSize) }

func (r *dotRenderer) Refresh() {
	r.circle.Refresh()
	r.icon.Refresh()
}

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

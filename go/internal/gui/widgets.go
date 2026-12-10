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
	kind     string
	state    chipState
	bg       *canvas.Circle
	icon     *canvas.Image
	mask     *canvas.Circle
	badgeBg  *canvas.Circle
	badge    *canvas.Text
	content  fyne.CanvasObject
	onTap    func()
	fill     color.Color
	label    string
	avatar   bool
	tip      hoverTip
	focused  bool
	disabled bool

	blinkMu   sync.Mutex
	blinkStop chan struct{}
	blinking  atomic.Bool
}

const (
	chipDim = 32
	chipHit = 40
)

func newChip(kind, label string, fill color.Color, onTap func()) *chip {
	c := &chip{kind: kind, onTap: onTap, fill: fill, label: label}
	c.bg = canvas.NewCircle(color.NRGBA{R: 0x47, G: 0x55, B: 0x69, A: 0xff})
	c.bg.StrokeWidth = 1.5
	c.icon = canvas.NewImageFromResource(statusIcon(kind, nrgba(fill)))
	c.icon.FillMode = canvas.ImageFillContain
	c.icon.CornerRadius = chipDim / 2
	iconSize := float32(chipDim)
	if kind == "kindlecloud" {
		// The Kindle mask carries transparent padding. Let it scale past the
		// disc so the silhouette reads as the chip's subject instead of a
		// small mark floating inside the circle.
		iconSize = 38
	}
	c.icon.SetMinSize(fyne.NewSize(iconSize, iconSize))
	if kind == "" {
		c.icon.Hide()
	}
	// A larger transparent hit target than the 32px visual circle keeps the
	// titlebar controls comfortable without making the icons look bulky.
	hit := canvas.NewRectangle(color.Transparent)
	hit.SetMinSize(fyne.NewSize(chipHit, chipHit))
	c.mask = canvas.NewCircle(color.NRGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 0xa8})
	c.mask.Hide()
	c.badgeBg = canvas.NewCircle(hex("#0f172a"))
	c.badge = canvas.NewText(chipBadge(chipOff), color.White)
	c.badge.TextSize = 9
	c.badge.TextStyle = fyne.TextStyle{Bold: true}
	c.badge.Alignment = fyne.TextAlignCenter
	content := container.NewWithoutLayout(hit, c.bg, c.icon, c.mask, c.badgeBg, c.badge)
	content.Layout = chipLayout{}
	c.content = content
	c.ExtendBaseWidget(c)
	c.applyChipVisual()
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
	if len(objects) != 6 {
		return
	}
	hit, bg, icon, mask, badgeBg, badge := objects[0], objects[1], objects[2], objects[3], objects[4], objects[5]
	hit.Resize(size)
	hit.Move(fyne.NewPos(0, 0))
	tileX := (size.Width - chipDim) / 2
	tileY := (size.Height - chipDim) / 2
	bg.Resize(fyne.NewSize(chipDim, chipDim))
	bg.Move(fyne.NewPos(tileX, tileY))
	iconSize := icon.MinSize()
	icon.Resize(iconSize)
	icon.Move(fyne.NewPos(tileX+(chipDim-iconSize.Width)/2, tileY+(chipDim-iconSize.Height)/2))
	mask.Resize(fyne.NewSize(chipDim, chipDim))
	mask.Move(fyne.NewPos(tileX, tileY))
	badgeBg.Resize(fyne.NewSize(13, 13))
	badgeBg.Move(fyne.NewPos(tileX+chipDim-13, tileY+chipDim-13))
	badge.Resize(fyne.NewSize(13, 13))
	badge.Move(fyne.NewPos(tileX+chipDim-13, tileY+chipDim-14))
}

func (chipLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(chipHit, chipHit) }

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
	if c.badge != nil {
		c.badge.Text = chipBadge(state)
		c.badge.Refresh()
	}
	c.applyChipVisual()
	if state == chipBusy {
		c.startBlink()
	}
}

// SetAvatarImage makes the WeRead chip double as the account avatar. A nil
// image falls back to the service mark; the state still comes from SetStatus.
func (c *chip) SetAvatarImage(img image.Image) {
	c.avatar = img != nil
	if img != nil {
		c.icon.Resource = nil
		c.icon.Image = img
		c.icon.CornerRadius = chipDim / 2
	} else {
		c.icon.Image = nil
		c.icon.Resource = statusIcon(c.kind, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
		c.icon.CornerRadius = 0
	}
	c.applyChipVisual()
}

func (c *chip) applyChipVisual() {
	if c == nil || c.bg == nil || c.icon == nil {
		return
	}
	on := c.state == chipOn
	busy := c.state == chipBusy
	errState := c.state == chipError
	var bg, stroke color.Color
	var opacity float64
	showMask := false
	switch c.kind {
	case "kindlecloud":
		// Light disc with a dark Kindle silhouette. This is the inverse of
		// the old white-on-navy treatment, so the mark reads as a cut-out
		// shape rather than a bright blob at 32px.
		bg, stroke = hex("#bae6fd"), hex("#0369a1")
		opacity = 0
		if !on && !busy && !errState {
			bg, stroke = hex("#cbd5e1"), hex("#64748b")
			opacity = 0
		}
		iconTone := color.NRGBA{R: 0x0b, G: 0x3a, B: 0x5b, A: 0xff}
		if !on && !busy && !errState {
			iconTone = color.NRGBA{R: 0x33, G: 0x41, B: 0x55, A: 0xff}
		}
		c.icon.Resource = statusIcon(c.kind, iconTone)
	case "kindledevice":
		bg = hex("#0f766e")
		stroke = hex("#2dd4bf")
		opacity = 0
		if !on && !busy && !errState {
			bg, stroke, opacity = hex("#334155"), hex("#64748b"), 0.45
		}
		c.icon.Resource = statusIcon(c.kind, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	case "weread":
		bg = hex("#0b3a5b")
		stroke = hex("#4ade80")
		if !on && !busy && !errState {
			bg, stroke = hex("#334155"), hex("#64748b")
		}
		if c.avatar {
			showMask = !on && !busy && !errState
		} else {
			c.icon.Resource = statusIcon("weread", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
			opacity = 0
			if !on && !busy && !errState {
				opacity = 0.45
			}
		}
	default:
		tone := nrgba(c.fill)
		bg = chipTint(tone, c.state)
		stroke = tone
		opacity = 0
		if c.state == chipOff {
			opacity = 0.5
		}
		c.icon.Resource = statusIcon(c.kind, tone)
	}
	if errState {
		bg, stroke = hex("#7f1d1d"), hex("#f87171")
	}
	if busy {
		stroke = hex("#fbbf24")
	}
	c.bg.FillColor = bg
	c.bg.StrokeColor = stroke
	// Focus is a border on this control, so it needs a solid color: the theme
	// focus token is a 16%-opacity fill and made the ring nearly invisible.
	// Re-applying it here also keeps the ring alive when SetStatus repaints.
	c.bg.StrokeWidth = 1.5
	if c.focused {
		c.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
		c.bg.StrokeWidth = 2
	}
	c.bg.Refresh()
	c.icon.Translucency = opacity
	c.icon.Refresh()
	if c.mask != nil {
		if showMask {
			c.mask.Show()
		} else {
			c.mask.Hide()
		}
		c.mask.Refresh()
	}
	c.Refresh()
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
		// The Kindle chips were renamed kindledevice/kindlecloud; keep the
		// opposite-phase blink the old "kindle" kind used so the USB/cloud
		// chips do not flash in lockstep with the WeRead chip.
		on := c.kind == "kindle" || c.kind == "kindledevice" || c.kind == "kindlecloud"
		for tick := 1; ; tick++ {
			select {
			case <-stop:
				return
			case <-ticker.C:
				on = !on
				if tick >= 6 {
					// Always restore full opacity: clearing blinking below
					// runs before this callback, so a Load() guard here would
					// drop the reset and leave the last dimmed frame painted.
					fyne.Do(func() {
						c.applyBlink(false)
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
	if c.onTap != nil && !c.Disabled() {
		c.onTap()
	}
}

// Disable/Enable/Disabled implement fyne.Disableable. A chip without an action
// (the static chips in the guide legends) reports disabled so Fyne's focus
// traversal skips it instead of stopping on an invisible, dead tab target.
func (c *chip) Disable() {
	if c != nil {
		c.disabled = true
	}
}
func (c *chip) Enable() {
	if c != nil {
		c.disabled = false
	}
}
func (c *chip) Disabled() bool {
	return c == nil || c.disabled || c.onTap == nil
}

func (c *chip) Cursor() desktop.Cursor {
	if c.onTap != nil && !c.Disabled() {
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
	case "cloud":
		return "Kindle 云端投送状态"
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
	if c.onTap == nil || c.Disabled() {
		return
	}
	c.focused = true
	c.applyChipVisual()
}

func (c *chip) FocusLost() {
	c.focused = false
	// applyChipVisual restores the state stroke color and the 1.5px ring;
	// leaving the focus color here made a blurred chip look focused forever.
	c.applyChipVisual()
}

// TypedRune completes fyne.Focusable. Without it the status chips fail the
// Focusable interface and Tab skips them entirely.
func (c *chip) TypedRune(rune) {}

// TypedKey must not activate the chip: Fyne sends key repeats there, so a held
// Enter/Space would recreate the account/cloud/USB dialog repeatedly. KeyDown
// only fires for the initial press.
func (c *chip) TypedKey(*fyne.KeyEvent) {}

func (c *chip) KeyDown(ev *fyne.KeyEvent) {
	if ev == nil || c.onTap == nil || c.Disabled() {
		return
	}
	switch ev.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		c.onTap()
	}
}

func (c *chip) KeyUp(*fyne.KeyEvent) {}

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

// tapLabel is a text-only card action matching the notes/sync labels.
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

// dotButton is a small tappable status dot. It keeps the original crisp
// circle + SVG sync glyph instead of a precomposed bitmap; it is not
// desktop.Hoverable, so entering it cannot fire the card's MouseOut.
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
// color-only signal; its glyph changes to an ellipsis.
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
	if d.onTap != nil {
		d.onTap()
	}
}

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

// countBadge is one of the card count indicators: the "友"/"我" prefix and a
// compact number, plus an optional red/blue state dot. It renders as a
// canvas.Text and (when needed) one canvas.Circle, so two count actions cost
// four nodes at most. It is not desktop.Hoverable; the card owns hover.
const progressBarHeight = float32(12)

// dualProgress draws the single reading percentage as a blue fill over a grey
// 100% track. The value is the higher of the WeRead cloud position and the
// Kindle local position; the source distinction was removed by request.
type dualProgress struct {
	widget.BaseWidget
	value int
	on    bool
	track *canvas.Rectangle
	fill  *canvas.Rectangle
	tip   hoverTip
	onTap func()
}

func newDualProgress(manager *tooltipManager) *dualProgress {
	p := &dualProgress{
		track: canvas.NewRectangle(theme.Color(theme.ColorNameInputBorder)),
		fill:  canvas.NewRectangle(hex("#3b82f6")),
	}
	p.track.CornerRadius = progressBarHeight / 2
	// The InputBorder fill is nearly the card surface in both themes; a
	// neutral 1px outline makes the full 100% extent perceptible (WCAG 1.4.11
	// non-text contrast) without darkening the track under the blue fill.
	p.track.StrokeColor = hex("#64748b")
	p.track.StrokeWidth = 1
	p.fill.CornerRadius = progressBarHeight / 2
	p.tip.bind(manager, "")
	p.ExtendBaseWidget(p)
	return p
}

func (p *dualProgress) Set(value int, on bool) {
	if p == nil {
		return
	}
	value = clampPercent(value)
	on = on && value > 0
	if p.value == value && p.on == on {
		return
	}
	p.value = value
	p.on = on
	p.Refresh()
}

func clampPercent(pct int) int {
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (p *dualProgress) hoverText() string {
	if !p.on {
		return ""
	}
	return fmt.Sprintf("阅读进度 %d%%（微信读书/Kindle 取较高值）", p.value)
}

func (p *dualProgress) CreateRenderer() fyne.WidgetRenderer {
	return &dualProgressRenderer{
		progress: p,
		objects:  []fyne.CanvasObject{p.track, p.fill},
	}
}

// dualProgress is deliberately not Hoverable/Tappable. As a child of the
// card, being Hoverable made Fyne send the card a MouseOut whenever the
// pointer crossed this 12px strip, dropping the card border/shadow/hint; and
// the 130x12 tap area was below WCAG 2.5.8. The card owns hover, and its hint
// already reports both reading-progress sources; taps fall through to the card.
func (p *dualProgress) Cursor() desktop.Cursor { return desktop.DefaultCursor }

func (p *dualProgress) AccessibilityLabel() string {
	if !p.on {
		return "阅读进度未知"
	}
	return fmt.Sprintf("阅读进度 %d%%", p.value)
}

// AccessibilityRole completes fyne.Accessible; without it the label above is
// never announced.
func (p *dualProgress) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleText
}

type dualProgressRenderer struct {
	progress *dualProgress
	objects  []fyne.CanvasObject
}

func (r *dualProgressRenderer) Layout(size fyne.Size) {
	p := r.progress
	p.track.Resize(size)
	p.track.Move(fyne.NewPos(0, 0))
	width := size.Width * float32(p.value) / 100
	if p.on && width < 1 {
		width = 1
	}
	p.fill.Resize(fyne.NewSize(width, size.Height))
	p.fill.Move(fyne.NewPos(0, 0))
}

func (r *dualProgressRenderer) MinSize() fyne.Size {
	return fyne.NewSize(10, progressBarHeight)
}

func (r *dualProgressRenderer) Refresh() {
	p := r.progress
	// Value changes must resize the fill even when the widget size did not
	// change; Fyne only calls Layout on resize.
	r.Layout(p.Size())
	if p.on {
		p.fill.Show()
	} else {
		p.fill.Hide()
	}
	p.fill.Refresh()
	p.track.Refresh()
}

func (r *dualProgressRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *dualProgressRenderer) Destroy() {}

type countBadge struct {
	widget.BaseWidget
	kind     string
	text     *canvas.Text
	exact    string
	mismatch bool
	dot      *canvas.Circle
	onTap    func()
	tip      hoverTip
}

const (
	countBadgeHeight = 24
	countBadgeDot    = 8
	countBadgeGutter = 10
)

func newCountBadge(kind string, fill color.Color, label string, onTap func()) *countBadge {
	b := &countBadge{onTap: onTap, kind: kind}
	b.text = canvas.NewText(label, fill)
	b.text.TextSize = 11
	b.text.TextStyle = fyne.TextStyle{Bold: true}
	b.text.Alignment = fyne.TextAlignLeading
	b.dot = canvas.NewCircle(color.Transparent)
	b.dot.StrokeWidth = 1
	b.dot.StrokeColor = theme.Color(theme.ColorNameInputBackground)
	b.dot.Hide()
	b.ExtendBaseWidget(b)
	return b
}

func nrgba(c color.Color) color.NRGBA {
	return color.NRGBAModel.Convert(c).(color.NRGBA)
}

// SetAccent keeps the badge readable after a theme switch.
func (b *countBadge) SetAccent(fill color.Color) {
	b.text.Color = fill
	if b.dot != nil {
		// A 1px halo in the card's own background color separates the red
		// mismatch dot from the digits in both light and dark themes.
		b.dot.StrokeColor = theme.Color(theme.ColorNameInputBackground)
		b.dot.Refresh()
	}
	b.text.Refresh()
}

func (b *countBadge) CreateRenderer() fyne.WidgetRenderer {
	return &countBadgeRenderer{badge: b, objects: []fyne.CanvasObject{b.text, b.dot}}
}

func (b *countBadge) SetText(text string) {
	b.text.Text = text
	b.text.Refresh()
}

func (b *countBadge) SetTextSize(size float32) {
	if b.text.TextSize == size {
		return
	}
	b.text.TextSize = size
	b.text.Refresh()
}

// SetExact keeps the precise value for tooltips and screen readers while the
// visible label stays compact.
func (b *countBadge) SetExact(text string) {
	b.exact = text
}

func (b *countBadge) SetMismatch(v bool) {
	b.mismatch = v
}

// SetDot shows a small state dot. A cloud surplus uses red; a local-only
// surplus uses blue.
func (b *countBadge) SetDot(fill color.Color, visible bool) {
	if visible {
		b.dot.FillColor = fill
		b.dot.StrokeColor = theme.Color(theme.ColorNameInputBackground)
		b.dot.Show()
		b.dot.Refresh()
	} else {
		b.dot.Hide()
	}
}

func (b *countBadge) Tapped(*fyne.PointEvent) {
	if b.onTap != nil {
		b.onTap()
	}
}

func (b *countBadge) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (b *countBadge) AccessibilityLabel() string {
	name := "友人内容"
	switch b.kind {
	case "hot":
		name = "热点划线"
	case "own":
		name = "我的笔记"
	}
	value := b.exact
	if value == "" {
		value = b.text.Text
	}
	if b.mismatch {
		return fmt.Sprintf("%s %s，与本地不一致", name, value)
	}
	return fmt.Sprintf("%s %s", name, value)
}

func (b *countBadge) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

type countBadgeRenderer struct {
	badge   *countBadge
	objects []fyne.CanvasObject
}

func (r *countBadgeRenderer) Layout(size fyne.Size) {
	textHeight := r.badge.text.MinSize().Height
	r.badge.text.Move(fyne.NewPos(0, (size.Height-textHeight)/2))
	r.badge.text.Resize(fyne.NewSize(size.Width-countBadgeGutter, textHeight))
	// The mismatch dot sits in the top-right corner, outside the digits.
	r.badge.dot.Move(fyne.NewPos(size.Width-countBadgeDot, 0))
	r.badge.dot.Resize(fyne.NewSize(countBadgeDot, countBadgeDot))
}

func (r *countBadgeRenderer) MinSize() fyne.Size {
	w := fyne.MeasureText(r.badge.text.Text, r.badge.text.TextSize, r.badge.text.TextStyle).Width
	return fyne.NewSize(w+countBadgeGutter, countBadgeHeight)
}

func (r *countBadgeRenderer) Refresh() {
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
// top-right corner: download when no AZW3 exists. Keep the original circle +
// geometric SVG mark rather than a font glyph; it stays crisp, is optically
// centered, and is not desktop.Hoverable, so it does not steal hover from the
// card.
type coverActionBadge struct {
	widget.BaseWidget
	circle *canvas.Circle
	// glyph is kept as the semantic state (and for tests); the visible mark is
	// drawn from icon so the arrow/cross cannot inherit a font baseline offset.
	glyph *canvas.Text
	icon  *canvas.Image
	onTap func()
	a11y  string
	tip   hoverTip
}

func newCoverActionBadge(glyph string, fill color.Color, onTap func()) *coverActionBadge {
	b := &coverActionBadge{
		circle: canvas.NewCircle(fill),
		glyph:  canvas.NewText(glyph, color.White),
		icon:   canvas.NewImageFromResource(coverActionIcon(glyph)),
		onTap:  onTap,
	}
	b.glyph.TextSize = 17
	b.glyph.TextStyle = fyne.TextStyle{Bold: true}
	b.glyph.Alignment = fyne.TextAlignCenter
	b.icon.FillMode = canvas.ImageFillContain
	b.ExtendBaseWidget(b)
	return b
}

// coverActionIcon draws the two cover actions as geometric SVG marks. Text
// glyphs (especially ↓) sit on a font baseline and are visibly low/right in a
// small circle; the paths below are centered in the 24x24 viewbox.
func coverActionIcon(glyph string) fyne.Resource {
	var path string
	switch glyph {
	case "×":
		path = `<path d="M6.5 6.5l11 11M17.5 6.5l-11 11" fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round"/>`
	default:
		path = `<path d="M12 5v14M6 13l6 6 6-6" fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/>`
	}
	return fyne.NewStaticResource("cover-action-"+glyph+".svg", []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">`+path+`</svg>`))
}

func (b *coverActionBadge) CreateRenderer() fyne.WidgetRenderer {
	return &coverActionBadgeRenderer{badge: b, objects: []fyne.CanvasObject{b.circle, b.icon}}
}

func (b *coverActionBadge) Tapped(*fyne.PointEvent) {
	if b.onTap != nil {
		b.onTap()
	}
}

func (b *coverActionBadge) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (b *coverActionBadge) AccessibilityLabel() string {
	if b.a11y != "" {
		return b.a11y
	}
	return "封面操作"
}

func (b *coverActionBadge) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

type coverActionBadgeRenderer struct {
	badge   *coverActionBadge
	objects []fyne.CanvasObject
}

func (r *coverActionBadgeRenderer) Layout(size fyne.Size) {
	r.badge.circle.Resize(size)
	r.badge.circle.Move(fyne.NewPos(0, 0))
	iconDim := float32(18)
	r.badge.icon.Resize(fyne.NewSize(iconDim, iconDim))
	r.badge.icon.Move(fyne.NewPos((size.Width-iconDim)/2, (size.Height-iconDim)/2))
}

func (r *coverActionBadgeRenderer) MinSize() fyne.Size {
	return fyne.NewSize(coverBadgeSize, coverBadgeSize)
}

func (r *coverActionBadgeRenderer) Refresh() {
	r.badge.circle.Refresh()
	r.badge.icon.Refresh()
}

func (r *coverActionBadgeRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *coverActionBadgeRenderer) Destroy() {}

// coverTransportBadge is the persistent bottom-right origin marker on a
// cover: a cloud for Amazon delivery and a USB trident for a local copy.
type coverTransportBadge struct {
	widget.BaseWidget
	circle *canvas.Circle
	icon   *canvas.Image
	kind   string
	a11y   string
}

func newCoverTransportBadge() *coverTransportBadge {
	b := &coverTransportBadge{
		circle: canvas.NewCircle(hex("#0b5cad")),
		icon:   canvas.NewImageFromResource(transportIcon("cloud", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})),
	}
	b.icon.FillMode = canvas.ImageFillContain
	b.ExtendBaseWidget(b)
	return b
}

func (b *coverTransportBadge) SetKind(kind string) {
	if b.kind == kind {
		return
	}
	b.kind = kind
	switch kind {
	case "cloud":
		b.circle.FillColor = hex("#0b5cad")
		b.a11y = "通过 Kindle 云端投送"
	case "usb":
		b.circle.FillColor = hex("#0f766e")
		b.a11y = "通过 USB 传输"
	default:
		b.circle.FillColor = hex("#475569")
		b.a11y = "下载来源未知"
	}
	b.icon.Resource = transportIcon(kind, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	b.circle.Refresh()
	b.icon.Refresh()
	b.Refresh()
}

func (b *coverTransportBadge) CreateRenderer() fyne.WidgetRenderer {
	return &coverTransportBadgeRenderer{badge: b, objects: []fyne.CanvasObject{b.circle, b.icon}}
}

func (b *coverTransportBadge) AccessibilityLabel() string { return b.a11y }

func (b *coverTransportBadge) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleText
}

type coverTransportBadgeRenderer struct {
	badge   *coverTransportBadge
	objects []fyne.CanvasObject
}

func (r *coverTransportBadgeRenderer) Layout(size fyne.Size) {
	r.badge.circle.Resize(size)
	r.badge.circle.Move(fyne.NewPos(0, 0))
	inset := float32(4)
	r.badge.icon.Resize(fyne.NewSize(size.Width-inset*2, size.Height-inset*2))
	r.badge.icon.Move(fyne.NewPos(inset, inset))
}

func (r *coverTransportBadgeRenderer) MinSize() fyne.Size {
	return fyne.NewSize(coverBadgeSize, coverBadgeSize)
}

func (r *coverTransportBadgeRenderer) Refresh() {
	r.badge.circle.Refresh()
	r.badge.icon.Refresh()
}

func (r *coverTransportBadgeRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *coverTransportBadgeRenderer) Destroy()                     {}

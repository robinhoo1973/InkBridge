package gui

import (
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	tooltipDelay       = 450 * time.Millisecond
	tooltipWatchPeriod = 100 * time.Millisecond
	tooltipTextSize    = 12
	tooltipMaxWidth    = 280
	tooltipPadX        = 8
	tooltipPadY        = 6
	tooltipLineGap     = 2
	tooltipOffsetX     = 14
	tooltipOffsetY     = 20
	tooltipMargin      = 6
)

// tooltipManager owns one lightweight floating label for a window. The layer
// lives in the root stack, not the canvas overlay stack: Fyne sends mouse
// events only to the top overlay, so an overlay would swallow card hover and
// hide itself at the next mouse move. A positioned, non-hoverable object in
// the content tree leaves hit-testing on the cards intact.
type tooltipManager struct {
	parent  *fyne.Container
	scroll  *container.Scroll
	host    *fyne.Container
	bubble  *tooltipBubble
	delay   time.Duration
	timer   *time.Timer
	armed   bool
	shown   bool
	text    string
	pointer fyne.Position

	watchStop  chan struct{}
	blocked    func() bool
	watchStart fyne.Position
	// owner is the hoverTip that armed the current bubble. Badge tips share
	// generic strings across cards, so text equality alone cannot tell which
	// control owns the bubble.
	owner *hoverTip
}

var (
	uiTooltipsMu sync.Mutex
	uiTooltips   = map[*ui]*tooltipManager{}
)

// tooltipManager returns the shared manager for this window. Keeping it lazy
// avoids touching gui.go and means cards constructed by tests get a manager
// only when they actually attach hover text.
func (u *ui) tooltipManager() *tooltipManager {
	if u == nil {
		return nil
	}
	uiTooltipsMu.Lock()
	defer uiTooltipsMu.Unlock()
	if m := uiTooltips[u]; m != nil {
		return m
	}
	var parent *fyne.Container
	if root, ok := u.root.(*fyne.Container); ok {
		parent = root
	} else if u.workspace != nil {
		parent = u.workspace
	}
	m := newTooltipManager(parent, u.catalogScroll, tooltipDelay)
	m.blocked = func() bool {
		// Full-window overlays cover the catalog: never float a stale card
		// tooltip over the login/QR screen.
		if u.loginOverlay != nil && u.loginOverlay.Visible() {
			return true
		}
		if u.guide != nil && u.guide.visible {
			return true
		}
		if u.detail == nil {
			return false
		}
		// Keep the bubble off the sheet during both the open state and the
		// closing animation, before restoreWorkspace re-enables the cards.
		return u.detail.visible || (u.detail.surface != nil && u.detail.surface.Visible())
	}
	uiTooltips[u] = m
	return m
}

func newTooltipManager(parent *fyne.Container, scroll *container.Scroll, delay time.Duration) *tooltipManager {
	m := &tooltipManager{
		parent: parent,
		scroll: scroll,
		bubble: newTooltipBubble(),
		delay:  delay,
	}
	m.host = container.NewWithoutLayout(m.bubble)
	m.host.Hide()
	if parent != nil {
		parent.Add(m.host)
	}
	return m
}

// Set updates the text of the current hover target. A visible tooltip is
// remeasured and repositioned immediately; a pending one picks the text up
// when its delay expires.
func (m *tooltipManager) Set(text string) {
	if m == nil {
		return
	}
	if strings.TrimSpace(text) == "" {
		m.Hide()
		return
	}
	if m.shown && text == m.text {
		// Per-move callers (e.g. the reading-progress bar) must not trigger a
		// full-window repaint for an unchanged bubble.
		return
	}
	m.text = text
	if m.shown {
		m.show()
	}
}

// MouseIn starts the short hover delay. at is the absolute pointer position.
func (m *tooltipManager) MouseIn(text string, at fyne.Position) {
	if m == nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		m.Hide()
		return
	}
	m.cancelTimer()
	m.text = text
	m.pointer = at
	m.armed = true
	if m.delay <= 0 {
		m.apply()
		return
	}
	m.timer = time.AfterFunc(m.delay, func() {
		fyne.Do(m.apply)
	})
}

// MouseMoved keeps a visible tooltip near the current pointer instead of the
// position where the pointer first entered the control.
func (m *tooltipManager) MouseMoved(at fyne.Position) {
	if m == nil {
		return
	}
	m.pointer = at
	// Do not re-place a visible bubble on every pointer event. Repositioning
	// meant a full-window repaint per mouse move on the Pi, which showed up as
	// hover stutter around the tooltip shadow.
}

// MouseOut cancels a pending tooltip and removes a visible one.
func (m *tooltipManager) MouseOut() {
	if m == nil {
		return
	}
	m.Hide()
}

// Dismiss hides the tooltip immediately, for click and scroll paths.
func (m *tooltipManager) Dismiss() {
	if m == nil {
		return
	}
	m.Hide()
}

// Scrolled keeps the manager usable as a scroll hook without consuming the
// wheel event from the catalog.
func (m *tooltipManager) Scrolled(*fyne.ScrollEvent) {
	if m == nil {
		return
	}
	m.Hide()
}

// Hide removes the floating bubble but leaves the target text in place, so a
// later MouseIn can show it again without recomputing the target state.
func (m *tooltipManager) Hide() {
	if m == nil {
		return
	}
	wasShown := m.shown
	m.cancelTimer()
	m.armed = false
	m.stopWatch()
	m.shown = false
	if m.host != nil {
		m.host.Hide()
	}
	if wasShown {
		m.refreshParent()
	}
}

func (m *tooltipManager) cancelTimer() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

func (m *tooltipManager) apply() {
	if m == nil {
		return
	}
	m.cancelTimer()
	if !m.armed {
		return
	}
	m.armed = false
	if m.blocked != nil && m.blocked() {
		m.Hide()
		return
	}
	m.show()
}

func (m *tooltipManager) show() {
	if m == nil || m.host == nil || m.bubble == nil || strings.TrimSpace(m.text) == "" {
		return
	}
	if m.blocked != nil && m.blocked() {
		m.Hide()
		return
	}
	m.bubble.SetText(m.text)
	m.place()

	m.host.Show()
	m.shown = true
	m.refreshParent()
	m.startWatch()
}

// place resizes the bubble to its current text and moves it relative to the
// latest pointer position. Callers must have set m.bubble and m.pointer.
func (m *tooltipManager) place() {
	if m == nil || m.bubble == nil || m.host == nil {
		return
	}
	min := m.bubble.MinSize()
	m.bubble.Resize(min)
	if m.parent != nil {
		m.host.Resize(m.parent.Size())
	}
	area := m.host.Size()
	origin := fyne.Position{}
	if m.parent != nil {
		if app := fyne.CurrentApp(); app != nil {
			origin = app.Driver().AbsolutePositionForObject(m.parent)
		}
	}
	local := m.pointer.Subtract(origin).Subtract(m.host.Position())
	m.bubble.Move(tooltipPosition(area, local, min))
}

// refreshParent repaints from a known canvas-connected parent. The tooltip
// layer may have just been added or toggled before it had a cached canvas, and
// Container.Show/Refresh alone do not reliably schedule that first frame.
func (m *tooltipManager) refreshParent() {
	if m == nil || m.parent == nil {
		return
	}
	app := fyne.CurrentApp()
	if app == nil {
		return
	}
	if canvas := app.Driver().CanvasForObject(m.parent); canvas != nil {
		canvas.Refresh(m.parent)
		return
	}
	m.parent.Refresh()
}

func (m *tooltipManager) startWatch() {
	m.stopWatch()
	if m.parent == nil && m.scroll == nil {
		return
	}
	stop := make(chan struct{})
	m.watchStop = stop
	m.watchStart = fyne.Position{}
	if m.scroll != nil {
		m.watchStart = m.scroll.Offset
	}
	hostSize := m.host.Size()
	go func() {
		ticker := time.NewTicker(tooltipWatchPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				fyne.Do(func() {
					if m.watchStop != stop || !m.shown {
						return
					}
					if m.blocked != nil && m.blocked() {
						m.Hide()
						return
					}
					if m.scroll != nil && m.scroll.Offset != m.watchStart {
						m.Hide()
						return
					}
					if m.host.Size() != hostSize {
						m.Hide()
					}
				})
			}
		}
	}()
}

func (m *tooltipManager) stopWatch() {
	if m.watchStop != nil {
		close(m.watchStop)
		m.watchStop = nil
	}
}

// tooltipPosition keeps the bubble near the pointer, flipping it left/up at
// the edges of the host and clamping it inside the visible area.
func tooltipPosition(area fyne.Size, pointer fyne.Position, bubble fyne.Size) fyne.Position {
	x := pointer.X + tooltipOffsetX
	y := pointer.Y + tooltipOffsetY
	if x+bubble.Width > area.Width-tooltipMargin {
		x = pointer.X - tooltipOffsetX - bubble.Width
	}
	if y+bubble.Height > area.Height-tooltipMargin {
		y = pointer.Y - tooltipOffsetY - bubble.Height
	}
	maxX := area.Width - bubble.Width - tooltipMargin
	maxY := area.Height - bubble.Height - tooltipMargin
	if maxX < tooltipMargin {
		x = tooltipMargin
	} else {
		x = clampTooltip(x, tooltipMargin, maxX)
	}
	if maxY < tooltipMargin {
		y = tooltipMargin
	} else {
		y = clampTooltip(y, tooltipMargin, maxY)
	}
	return fyne.NewPos(x, y)
}

func clampTooltip(v, min, max float32) float32 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// hoverTip is the small adapter embedded by card controls. It keeps the
// existing control accessibility label untouched; the tooltip is visual-only.
type hoverTip struct {
	manager *tooltipManager
	text    string
}

func (h *hoverTip) bind(manager *tooltipManager, text string) {
	h.manager = manager
	h.text = text
}

func (h *hoverTip) setText(text string) {
	if h == nil {
		return
	}
	previous := h.text
	h.text = text
	// If this hover owns the currently displayed bubble, update the visible
	// text too. Ownership, not string equality, is required: two cards can show
	// the same generic badge text, and the background card must not rewrite the
	// tooltip under the pointer.
	if h.manager != nil && previous != text && h.manager.owner == h && h.manager.text == previous {
		h.manager.Set(text)
	}
}

func (h *hoverTip) in(ev *desktop.MouseEvent) {
	if h == nil || h.manager == nil || strings.TrimSpace(h.text) == "" {
		return
	}
	at := fyne.Position{}
	if ev != nil {
		at = ev.AbsolutePosition
	}
	h.manager.owner = h
	h.manager.MouseIn(h.text, at)
}

func (h *hoverTip) move(ev *desktop.MouseEvent) {
	if h == nil || h.manager == nil || ev == nil {
		return
	}
	h.manager.MouseMoved(ev.AbsolutePosition)
}

func (h *hoverTip) out() {
	if h != nil && h.manager != nil {
		h.manager.MouseOut()
	}
}

func (h *hoverTip) click() {
	if h != nil && h.manager != nil {
		h.manager.Dismiss()
	}
}

// tooltipBubble draws a rounded, shadowed label using canvas primitives. It is
// deliberately not Hoverable/Tappable/Scrollable, so walking the content tree
// keeps the card underneath as the mouse target.
type tooltipBubble struct {
	widget.BaseWidget
	bg         *canvas.Rectangle
	texts      []*canvas.Text
	lines      []string
	text       string
	textSize   float32
	contentW   float32
	lineH      float32
	minSize    fyne.Size
	padX, padY float32
	lineGap    float32
}

func newTooltipBubble() *tooltipBubble {
	b := &tooltipBubble{
		bg:       canvas.NewRectangle(theme.Color(theme.ColorNameMenuBackground)),
		textSize: tooltipTextSize,
		padX:     tooltipPadX,
		padY:     tooltipPadY,
		lineGap:  tooltipLineGap,
	}
	b.bg.CornerRadius = 6
	b.bg.StrokeWidth = 1
	b.ExtendBaseWidget(b)
	return b
}

func (b *tooltipBubble) SetText(text string) {
	if b == nil {
		return
	}
	b.text = text
	b.lines = wrapTooltipText(text, tooltipMaxWidth-2*tooltipPadX, b.textSize)
	b.syncTexts()
	b.measure()
	b.Refresh()
}

// MinSize is stable before the first renderer exists, which keeps layout tests
// independent of a running painter.
func (b *tooltipBubble) MinSize() fyne.Size {
	if b == nil {
		return fyne.Size{}
	}
	return b.minSize
}

func (b *tooltipBubble) Refresh() {
	if b == nil {
		return
	}
	b.applyStyle()
	b.BaseWidget.Refresh()
}

func (b *tooltipBubble) syncTexts() {
	for len(b.texts) < len(b.lines) {
		t := canvas.NewText("", theme.Color(theme.ColorNameForeground))
		t.TextSize = b.textSize
		t.Alignment = fyne.TextAlignLeading
		b.texts = append(b.texts, t)
	}
	for i, t := range b.texts {
		if i < len(b.lines) {
			t.Text = b.lines[i]
			t.Show()
		} else {
			t.Hide()
		}
	}
}

func (b *tooltipBubble) measure() {
	style := fyne.TextStyle{}
	b.lineH = fyne.MeasureText("国Ag", b.textSize, style).Height
	b.contentW = 0
	for _, line := range b.lines {
		if w := fyne.MeasureText(line, b.textSize, style).Width; w > b.contentW {
			b.contentW = w
		}
	}
	height := 2 * b.padY
	if n := len(b.lines); n > 0 {
		height += float32(n) * b.lineH
		height += float32(n-1) * b.lineGap
	}
	if b.contentW < 1 {
		b.contentW = 1
	}
	b.minSize = fyne.NewSize(b.contentW+2*b.padX, height)
}

func (b *tooltipBubble) applyStyle() {
	b.bg.FillColor = theme.Color(theme.ColorNameMenuBackground)
	b.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	b.bg.StrokeWidth = 1
	b.bg.CornerRadius = 6
	b.bg.Shadow = canvas.Shadow{
		Color:      theme.Color(theme.ColorNameShadow),
		BlurRadius: 8,
		Offset:     fyne.NewPos(0, 2),
		Variant:    canvas.DropShadow,
	}
	fg := theme.Color(theme.ColorNameForeground)
	for _, t := range b.texts {
		t.Color = fg
		t.TextSize = b.textSize
	}
}

func (b *tooltipBubble) CreateRenderer() fyne.WidgetRenderer {
	b.applyStyle()
	return &tooltipBubbleRenderer{bubble: b}
}

type tooltipBubbleRenderer struct {
	bubble *tooltipBubble
}

func (r *tooltipBubbleRenderer) Layout(size fyne.Size) {
	b := r.bubble
	b.bg.Move(fyne.NewPos(0, 0))
	b.bg.Resize(size)
	y := b.padY
	for i, t := range b.texts {
		if i >= len(b.lines) {
			continue
		}
		t.Move(fyne.NewPos(b.padX, y))
		t.Resize(fyne.NewSize(b.contentW, b.lineH))
		y += b.lineH + b.lineGap
	}
}

func (r *tooltipBubbleRenderer) MinSize() fyne.Size {
	return r.bubble.MinSize()
}

func (r *tooltipBubbleRenderer) Refresh() {
	r.bubble.bg.Refresh()
	for _, t := range r.bubble.texts {
		t.Refresh()
	}
}

func (r *tooltipBubbleRenderer) Objects() []fyne.CanvasObject {
	objs := make([]fyne.CanvasObject, 0, len(r.bubble.texts)+1)
	objs = append(objs, r.bubble.bg)
	for _, t := range r.bubble.texts {
		objs = append(objs, t)
	}
	return objs
}

func (r *tooltipBubbleRenderer) Destroy() {}

func wrapTooltipText(text string, maxWidth, textSize float32) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	style := fyne.TextStyle{}
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		line := make([]rune, 0, len(paragraph))
		for _, r := range paragraph {
			line = append(line, r)
			if len(line) > 1 && fyne.MeasureText(string(line), textSize, style).Width > maxWidth {
				line = line[:len(line)-1]
				lines = append(lines, string(line))
				line = []rune{r}
			}
		}
		if len(line) > 0 {
			lines = append(lines, string(line))
		}
	}
	return lines
}

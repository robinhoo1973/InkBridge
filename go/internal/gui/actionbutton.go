package gui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// actionButton is a theme-styled button that exposes its icon as a canvas
// object. The standard widget.Button owns a private renderer, so onboarding
// cannot scale its icon; this control keeps the same visual grammar while
// making the icon directly animatable.
type actionButton struct {
	widget.BaseWidget
	Text       string
	Icon       fyne.Resource
	Importance widget.Importance
	OnTapped   func()

	background *canvas.Rectangle
	icon       *canvas.Image
	label      *canvas.Text
	disabled   bool
	hovered    bool
	focused    bool
}

func newActionButton(text string, icon fyne.Resource, tapped func()) *actionButton {
	b := &actionButton{Text: text, Icon: icon, OnTapped: tapped}
	b.background = canvas.NewRectangle(theme.Color(theme.ColorNameButton))
	b.background.CornerRadius = theme.Size(theme.SizeNameInputRadius)
	b.icon = canvas.NewImageFromResource(icon)
	b.icon.FillMode = canvas.ImageFillContain
	b.label = canvas.NewText(text, theme.Color(theme.ColorNameForeground))
	b.label.TextSize = theme.TextSize()
	b.ExtendBaseWidget(b)
	b.applyTheme()
	return b
}

func (b *actionButton) CreateRenderer() fyne.WidgetRenderer {
	return &actionButtonRenderer{button: b, objects: []fyne.CanvasObject{b.background, b.icon, b.label}}
}

func (b *actionButton) SetText(text string) {
	if b == nil || b.Text == text {
		return
	}
	b.Text = text
	b.label.Text = text
	b.Refresh()
}

func (b *actionButton) Disable() {
	if b == nil || b.disabled {
		return
	}
	b.disabled = true
	b.Refresh()
}

func (b *actionButton) Enable() {
	if b == nil || !b.disabled {
		return
	}
	b.disabled = false
	b.Refresh()
}

func (b *actionButton) Disabled() bool { return b == nil || b.disabled }

func (b *actionButton) Tapped(*fyne.PointEvent) {
	if b == nil || b.disabled || b.OnTapped == nil {
		return
	}
	b.OnTapped()
}

func (b *actionButton) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (b *actionButton) MouseIn(*desktop.MouseEvent) {
	if b == nil || b.disabled {
		return
	}
	b.hovered = true
	b.applyTheme()
}

func (b *actionButton) MouseMoved(*desktop.MouseEvent) {}

func (b *actionButton) MouseOut() {
	if b == nil {
		return
	}
	b.hovered = false
	b.applyTheme()
}

func (b *actionButton) FocusGained() {
	if b == nil {
		return
	}
	b.focused = true
	b.applyTheme()
}

func (b *actionButton) FocusLost() {
	if b == nil {
		return
	}
	b.focused = false
	b.applyTheme()
}

// TypedRune completes fyne.Focusable. Without it Tab skips every custom
// toolbar button, so 刷新/笔记同步/使用引导/下载队列/同步进度/查看详情 were
// pointer-only despite implementing FocusGained/FocusLost.
func (b *actionButton) TypedRune(rune) {}

// TypedKey must not activate the button: Fyne delivers repeats to TypedKey
// (processKeyPressed' default branch), so holding Enter/Space would open the
// queue/health/account dialogs again at the OS repeat rate. KeyDown is only
// dispatched for the initial press.
func (b *actionButton) TypedKey(*fyne.KeyEvent) {}

func (b *actionButton) KeyDown(ev *fyne.KeyEvent) {
	if b == nil || ev == nil || b.disabled {
		return
	}
	if ev.Name == fyne.KeyReturn || ev.Name == fyne.KeyEnter || ev.Name == fyne.KeySpace {
		b.Tapped(nil)
	}
}

func (b *actionButton) KeyUp(*fyne.KeyEvent) {}

func (b *actionButton) AccessibilityLabel() string {
	if b == nil {
		return ""
	}
	return b.Text
}

func (b *actionButton) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

func (b *actionButton) applyTheme() {
	if b == nil || b.background == nil {
		return
	}
	fg := theme.Color(theme.ColorNameForeground)
	bg := theme.Color(theme.ColorNameButton)
	var iconColor fyne.ThemeColorName
	colored := true
	switch {
	case b.disabled:
		fg = theme.Color(theme.ColorNameDisabled)
		bg = theme.Color(theme.ColorNameDisabledButton)
		iconColor = theme.ColorNameDisabled
		colored = false
	case b.Importance == widget.HighImportance:
		fg = theme.Color(theme.ColorNameForegroundOnPrimary)
		bg = theme.Color(theme.ColorNamePrimary)
		iconColor = theme.ColorNameForegroundOnPrimary
	case b.Importance == widget.WarningImportance:
		fg = theme.Color(theme.ColorNameForegroundOnWarning)
		bg = theme.Color(theme.ColorNameWarning)
		iconColor = theme.ColorNameForegroundOnWarning
	case b.Importance == widget.DangerImportance:
		fg = theme.Color(theme.ColorNameForegroundOnError)
		bg = theme.Color(theme.ColorNameError)
		iconColor = theme.ColorNameForegroundOnError
	case b.Importance == widget.SuccessImportance:
		fg = theme.Color(theme.ColorNameForegroundOnSuccess)
		bg = theme.Color(theme.ColorNameSuccess)
		iconColor = theme.ColorNameForegroundOnSuccess
	default:
		colored = false
		if b.Importance == widget.LowImportance {
			bg = color.Transparent
		}
	}
	if b.focused && !b.disabled {
		fg = theme.Color(theme.ColorNameForegroundOnPrimary)
		bg = theme.Color(theme.ColorNamePrimary)
		iconColor = theme.ColorNameForegroundOnPrimary
	}
	if b.hovered && !b.disabled {
		// Semantic buttons (warning/danger/success/high) keep their role color
		// on hover; only neutral buttons switch to the hover surface.
		switch {
		case b.focused:
			bg = theme.Color(theme.ColorNamePrimary)
			fg = theme.Color(theme.ColorNameForegroundOnPrimary)
			iconColor = theme.ColorNameForegroundOnPrimary
		case !colored:
			bg = theme.Color(theme.ColorNameHover)
		}
	}
	b.background.FillColor = bg
	b.label.Color = fg
	if b.icon != nil && b.Icon != nil {
		// Themed icons are baked in the foreground color. When the background
		// flips to the primary fill (focus/high importance), leaving the dark
		// foreground glyph in place dropped it to ~2.8:1 light / 2.0:1 dark.
		icon := b.Icon
		if iconColor != "" {
			icon = theme.NewColoredResource(icon, iconColor)
		}
		b.icon.Resource = icon
		b.icon.Translucency = 0
		b.icon.Refresh()
	}
	b.background.Refresh()
	b.label.Refresh()
}

type actionButtonRenderer struct {
	button  *actionButton
	objects []fyne.CanvasObject
}

func (r *actionButtonRenderer) Layout(size fyne.Size) {
	b := r.button
	b.background.Resize(size)
	b.background.Move(fyne.NewPos(0, 0))

	iconSize := theme.Size(theme.SizeNameInlineIcon)
	gap := theme.Size(theme.SizeNamePadding)
	labelSize := b.label.MinSize()
	contentW := labelSize.Width + iconSize
	if b.Icon != nil && b.Text != "" {
		contentW += gap
	}
	x := (size.Width - contentW) / 2
	y := (size.Height - iconSize) / 2
	if b.Icon != nil {
		b.icon.Resize(fyne.NewSize(iconSize, iconSize))
		b.icon.Move(fyne.NewPos(x, y))
		x += iconSize + gap
	}
	labelH := labelSize.Height
	b.label.Resize(fyne.NewSize(labelSize.Width, labelH))
	b.label.Move(fyne.NewPos(x, (size.Height-labelH)/2))
}

func (r *actionButtonRenderer) MinSize() fyne.Size {
	b := r.button
	pad := theme.Size(theme.SizeNameInnerPadding) * 2
	iconSize := theme.Size(theme.SizeNameInlineIcon)
	gap := theme.Size(theme.SizeNamePadding)
	labelSize := b.label.MinSize()
	w := labelSize.Width
	h := labelSize.Height
	if b.Icon != nil {
		w += iconSize
		if b.Text != "" {
			w += gap
		}
		if iconSize > h {
			h = iconSize
		}
	}
	return fyne.NewSize(w+pad, h+pad)
}

func (r *actionButtonRenderer) Refresh() {
	r.button.applyTheme()
	r.Layout(r.button.Size())
}

func (r *actionButtonRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *actionButtonRenderer) Destroy()                     {}

package gui

import (
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// inkTheme keeps Fyne's widgets while using InkBridge's slate/blue palette.
type inkTheme struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func newInkTheme(variant fyne.ThemeVariant) fyne.Theme {
	base := theme.DarkTheme()
	if variant == theme.VariantLight {
		base = theme.LightTheme()
	}
	return &inkTheme{Theme: base, variant: variant}
}

func (t *inkTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	if t.variant == theme.VariantLight {
		switch name {
		case theme.ColorNameBackground:
			return hex("#f1f5f9")
		case theme.ColorNameButton, theme.ColorNameInputBackground, theme.ColorNameMenuBackground:
			return hex("#ffffff")
		case theme.ColorNameForeground:
			return hex("#1f2937")
		case theme.ColorNameDisabled, theme.ColorNamePlaceHolder:
			return hex("#94a3b8")
		case theme.ColorNameHover, theme.ColorNamePressed:
			return hex("#e2e8f0")
		case theme.ColorNameInputBorder, theme.ColorNameSeparator:
			return hex("#e5e7eb")
		case theme.ColorNamePrimary:
			return hex("#2563eb")
		case theme.ColorNameForegroundOnPrimary:
			return hex("#ffffff")
		case theme.ColorNameSelection:
			return color.NRGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0x33}
		case theme.ColorNameSuccess:
			return hex("#15803d")
		case theme.ColorNameWarning:
			return hex("#b45309")
		case theme.ColorNameError:
			return hex("#b91c1c")
		}
		return t.Theme.Color(name, t.variant)
	}
	switch name {
	case theme.ColorNameBackground:
		return hex("#0f172a")
	case theme.ColorNameButton, theme.ColorNameInputBackground, theme.ColorNameMenuBackground:
		return hex("#1e293b")
	case theme.ColorNameForeground:
		return hex("#e5e7eb")
	case theme.ColorNameDisabled, theme.ColorNamePlaceHolder:
		return hex("#64748b")
	case theme.ColorNameHover, theme.ColorNamePressed:
		return hex("#334155")
	case theme.ColorNameInputBorder, theme.ColorNameSeparator:
		return hex("#334155")
	case theme.ColorNamePrimary:
		return hex("#60a5fa")
	case theme.ColorNameForegroundOnPrimary:
		return hex("#0f172a")
	case theme.ColorNameSelection:
		return color.NRGBA{R: 0x60, G: 0xa5, B: 0xfa, A: 0x44}
	case theme.ColorNameSuccess:
		return hex("#4ade80")
	case theme.ColorNameWarning:
		return hex("#fbbf24")
	case theme.ColorNameError:
		return hex("#f87171")
	}
	return t.Theme.Color(name, t.variant)
}

func hex(s string) color.Color {
	v, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

package gui

import (
	"bytes"
	"image/png"
	"testing"

	"fyne.io/fyne/v2/theme"
)

func TestQRImage(t *testing.T) {
	img := qrImage([]string{"█▀", "▄ "})
	if img == nil {
		t.Fatal("nil QR image")
	}
	if got := img.Bounds().Dx(); got != (2+8)*4 {
		t.Fatalf("QR width = %d", got)
	}
	// Top-left module is dark after the 4-module quiet zone.
	r, g, b, _ := img.At(4*4+1, 4*4+1).RGBA()
	if r != 0 || g != 0 || b != 0 {
		t.Fatalf("expected black module, got %d %d %d", r, g, b)
	}
}

func TestAppIconPNG(t *testing.T) {
	res := appIcon()
	if res == nil {
		t.Fatal("nil icon")
	}
	img, err := png.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
		t.Fatalf("icon bounds = %v", img.Bounds())
	}
}

func TestInkThemeColors(t *testing.T) {
	dark := newInkTheme(theme.VariantDark)
	if dark.Color(theme.ColorNameBackground, theme.VariantDark) == nil {
		t.Fatal("nil background")
	}
	if dark.Color(theme.ColorNamePrimary, theme.VariantDark) == nil {
		t.Fatal("nil primary")
	}
	if _, ok := dark.Color(theme.ColorNameBackground, theme.VariantDark).(interface {
		RGBA() (uint32, uint32, uint32, uint32)
	}); !ok {
		t.Fatal("background is not a color")
	}
}

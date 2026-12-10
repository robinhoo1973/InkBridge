package gui

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"sync"

	"fyne.io/fyne/v2"
	xdraw "golang.org/x/image/draw"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// The compact card renderer draws one cover bitmap and one badge bitmap per
// card instead of a tree of containers. Both bitmaps are precomposed at the
// display size so the software painter only blits them; it never re-samples a
// 224x300 cover for every card on every frame.
const (
	cardArtCacheMax  = 192
	cardArtSuper     = 4
	cardCornerRadius = 4
)

type cardArtKey struct {
	bookID   string
	coverURL string
	src      uintptr
	dark     bool
	local    bool
	inWeRead bool
	scale    int
}

var (
	cardArtMu    sync.Mutex
	cardArtCache = map[cardArtKey]image.Image{}
	cardArtOrder []cardArtKey
)

// canvasScale returns the device pixel scale as an integer. The card art cache
// keys include it so theme/DPI changes cannot reuse a bitmap at the wrong size.
func canvasScale() int {
	// Settings().Scale() is the stored user preference (0 when unset), not the
	// real canvas scale. On Windows 150%/200% or Linux auto-HiDPI that composed
	// covers at 1x and let the painter upscale them. Prefer the live canvas
	// scale; fall back to the preference only when no window is available.
	if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
		for _, w := range app.Driver().AllWindows() {
			if w == nil || w.Canvas() == nil {
				continue
			}
			if s := int(math.Round(float64(w.Canvas().Scale()))); s >= 1 && s <= 3 {
				return s
			}
		}
	}
	if app := fyne.CurrentApp(); app != nil {
		if s := int(math.Round(float64(app.Settings().Scale()))); s >= 1 && s <= 3 {
			return s
		}
	}
	return 1
}

// imageIdentity distinguishes two decoded covers for the same book URL (for
// example a retry after a corrupt download). Decoded covers are pointers.
func imageIdentity(img image.Image) uintptr {
	if img == nil {
		return 0
	}
	v := reflect.ValueOf(img)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		if !v.IsNil() {
			return v.Pointer()
		}
	}
	return 0
}

// coverPlaceholderColors is shared by the live placeholder objects and the
// composed cover background so a cover that fails to load still gets the same
// blue/gray letterbox bars.
func coverPlaceholderColors(dark, inWeRead, local bool) (bg, glyph, title color.Color) {
	if local {
		if dark {
			return hex("#1e3a8a"), color.White, hex("#cbd5e1")
		}
		if inWeRead {
			return hex("#dbeafe"), hex("#64748b"), hex("#334155")
		}
		return hex("#f3f4f6"), hex("#64748b"), hex("#334155")
	}
	// No local book: a muted cover plus the download badge is the whole
	// "not on this device yet" signal. The glyph and the 10px title are text,
	// so they still need WCAG AA contrast against their own cover tint
	// (#e5e7eb light, #111827 dark) rather than the 2.05/3.73 the old
	// placeholder greys provided.
	if dark {
		return hex("#111827"), hex("#94a3b8"), hex("#94a3b8")
	}
	return hex("#e5e7eb"), hex("#475569"), hex("#475569")
}

// cardCoverArt returns the cover scaled and letterboxed into the 112x150 card
// slot, with rounded corners baked into the alpha channel. Translucency is a
// canvas.Image property (kept on the live object) so the separate badge bitmap
// stays opaque.
func cardCoverArt(src image.Image, b *model.Book, dark bool, scale int) image.Image {
	if src == nil || b == nil {
		return nil
	}
	key := cardArtKey{
		bookID: b.BookID, coverURL: b.CoverURL, src: imageIdentity(src),
		dark: dark, local: hasLocal(b), inWeRead: b.InWeRead, scale: scale,
	}
	cardArtMu.Lock()
	if img := cardArtCache[key]; img != nil {
		cardArtMu.Unlock()
		return img
	}
	cardArtMu.Unlock()

	w, h := cardCoverWidth*scale, cardCoverHeight*scale
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bg, _, _ := coverPlaceholderColors(key.dark, key.inWeRead, key.local)
	fillRGBA(dst, dst.Bounds(), bg)

	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw > 0 && sh > 0 {
		ratio := math.Min(float64(w)/float64(sw), float64(h)/float64(sh))
		dw := int(float64(sw)*ratio + 0.5)
		dh := int(float64(sh)*ratio + 0.5)
		if dw < 1 {
			dw = 1
		}
		if dh < 1 {
			dh = 1
		}
		x0 := (w - dw) / 2
		y0 := (h - dh) / 2
		// The card cover previously used canvas.ImageScaleFastest; nearest
		// neighbour keeps that look and avoids a visible first-paint stall when
		// 35 covers are composed during the initial render or a theme flip.
		xdraw.NearestNeighbor.Scale(dst, image.Rect(x0, y0, x0+dw, y0+dh), src, sb, xdraw.Over, nil)
	}
	roundCoverCorners(dst, cardCornerRadius*scale)

	cardArtMu.Lock()
	if existing := cardArtCache[key]; existing != nil {
		cardArtMu.Unlock()
		return existing
	}
	if len(cardArtOrder) >= cardArtCacheMax {
		drop := len(cardArtOrder) / 3
		if drop < 1 {
			drop = 1
		}
		for _, old := range cardArtOrder[:drop] {
			delete(cardArtCache, old)
		}
		cardArtOrder = append([]cardArtKey(nil), cardArtOrder[drop:]...)
	}
	cardArtCache[key] = dst
	cardArtOrder = append(cardArtOrder, key)
	cardArtMu.Unlock()
	return dst
}

func fillRGBA(dst *image.RGBA, r image.Rectangle, c color.Color) {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	cc := color.RGBA{R: n.R, G: n.G, B: n.B, A: n.A}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := dst.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x++ {
			dst.Pix[off] = cc.R
			dst.Pix[off+1] = cc.G
			dst.Pix[off+2] = cc.B
			dst.Pix[off+3] = cc.A
			off += 4
		}
	}
}

// roundCoverCorners clears pixels outside the rounded-rectangle mask. Covers
// are opaque; anti-aliasing the edge is not worth a second pass at this size.
func roundCoverCorners(img *image.RGBA, radius int) {
	if radius <= 0 {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if radius*2 > w {
		radius = w / 2
	}
	if radius*2 > h {
		radius = h / 2
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var cx, cy int
			inside := false
			switch {
			case x < radius && y < radius:
				cx, cy = radius, radius
			case x >= w-radius && y < radius:
				cx, cy = w-radius-1, radius
			case x < radius && y >= h-radius:
				cx, cy = radius, h-radius-1
			case x >= w-radius && y >= h-radius:
				cx, cy = w-radius-1, h-radius-1
			default:
				inside = true
			}
			if inside {
				continue
			}
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy > radius*radius {
				img.SetRGBA(x, y, color.RGBA{})
			}
		}
	}
}

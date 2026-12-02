package gui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"

	"fyne.io/fyne/v2"
)

var (
	cardIconMu    sync.Mutex
	cardIconCache = map[string]fyne.Resource{}

	countIconMu    sync.Mutex
	countIconCache = map[string]fyne.Resource{}
)

// countIcon draws the cloud (remote WeRead) or storage (local download)
// glyph used by the four card count badges.
func countIcon(kind string, fill color.NRGBA) fyne.Resource {
	key := fmt.Sprintf("%s-%02x%02x%02x", kind, fill.R, fill.G, fill.B)
	countIconMu.Lock()
	defer countIconMu.Unlock()
	if res := countIconCache[key]; res != nil {
		return res
	}
	const size = 24
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	set := func(x, y int) {
		if x >= 0 && y >= 0 && x < size && y < size {
			img.Set(x, y, fill)
		}
	}
	circle := func(x, y, cx, cy, r int) bool {
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= r*r
	}
	switch kind {
	case "cloud":
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if circle(x, y, 7, 15, 5) || circle(x, y, 12, 11, 6) ||
					circle(x, y, 17, 14, 5) || (y >= 14 && y <= 19 && x >= 4 && x <= 20) {
					set(x, y)
				}
			}
		}
	case "friend":
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if circle(x, y, 8, 8, 3) || circle(x, y, 16, 9, 2) ||
					roundedInside(x, y, 3, 13, 14, 21, 3) ||
					roundedInside(x, y, 13, 14, 22, 21, 2) {
					set(x, y)
				}
			}
		}
	case "own":
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if circle(x, y, 12, 7, 4) || roundedInside(x, y, 6, 12, 18, 21, 4) {
					set(x, y)
				}
			}
		}
	default:
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if roundedInside(x, y, 3, 4, 21, 20, 3) {
					set(x, y)
				}
			}
		}
		for _, yy := range []int{9, 14} {
			for x := 6; x <= 18; x++ {
				if x >= 0 && yy >= 0 && x < size && yy < size {
					img.Set(x, yy, color.NRGBA{})
				}
			}
		}
		img.Set(17, 17, color.NRGBA{})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	res := fyne.NewStaticResource(key+".png", buf.Bytes())
	countIconCache[key] = res
	return res
}

// cardIcon draws the small KOReader/Kindle badge used on cover cards, matching
// the Python rounded-square book icons.
func cardIcon(kind string, active bool) fyne.Resource {
	key := kind
	if active {
		key += "-on"
	} else {
		key += "-off"
	}
	cardIconMu.Lock()
	defer cardIconMu.Unlock()
	if res := cardIconCache[key]; res != nil {
		return res
	}
	const size = 52
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fill := color.NRGBA{R: 0xcb, G: 0xd5, B: 0xe1, A: 0xff}
	if active && kind == "koreader" {
		fill = color.NRGBA{R: 0x0e, G: 0xa5, B: 0xe9, A: 0xff}
	}
	if active && kind == "kindle" {
		fill = color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	}
	if active && kind == "azw3" {
		fill = color.NRGBA{R: 0x10, G: 0xb9, B: 0x81, A: 0xff}
	}
	white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	glyph := white
	if kind == "azw3" {
		// White on the green/gray square is only ~2.5:1. A dark ink glyph
		// keeps the downloaded check readable on both active and idle fills.
		glyph = color.NRGBA{R: 0x05, G: 0x2e, B: 0x16, A: 0xff}
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if roundedInside(x, y, 0, 0, size, size, 12) {
				img.Set(x, y, fill)
			}
		}
	}
	if kind == "koreader" {
		fillPoly(img, white, [][2]int{{10, 14}, {22, 18}, {22, 40}, {10, 36}})
		fillPoly(img, white, [][2]int{{42, 14}, {30, 18}, {30, 40}, {42, 36}})
	} else if kind == "azw3" {
		fillPoly(img, glyph, [][2]int{{14, 13}, {24, 17}, {24, 40}, {14, 36}})
		fillPoly(img, glyph, [][2]int{{38, 13}, {28, 17}, {28, 40}, {38, 36}})
		fillPoly(img, glyph, [][2]int{{19, 23}, {24, 28}, {34, 17}, {38, 21}, {24, 36}})
	} else {
		for y := 10; y <= 40; y++ {
			for x := 14; x <= 38; x++ {
				if x <= 16 || x >= 36 || y <= 12 || y >= 38 {
					img.Set(x, y, white)
				}
			}
		}
		for _, y := range []int{18, 24, 30} {
			for x := 20; x <= 32; x++ {
				img.Set(x, y, white)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	res := fyne.NewStaticResource(key+".png", buf.Bytes())
	cardIconCache[key] = res
	return res
}

// appIcon draws the InkBridge open-book mark without shipping a binary asset.
func appIcon() fyne.Resource {
	const size = 256
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	blue := color.NRGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff}
	white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	// Rounded square background.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if roundedInside(x, y, 8, 8, size-8, size-8, 54) {
				img.Set(x, y, blue)
			}
		}
	}
	// Two open pages plus a spine, matching the Python-generated icon.
	fillPoly(img, white, [][2]int{{48, 78}, {116, 100}, {116, 198}, {48, 178}})
	fillPoly(img, white, [][2]int{{208, 78}, {140, 100}, {140, 198}, {208, 178}})
	draw.Draw(img, image.Rect(120, 40, 136, 170), &image.Uniform{C: blue}, image.Point{}, draw.Src)
	// Bookmark dot.
	for y := 30; y < 62; y++ {
		for x := 104; x < 152; x++ {
			dx, dy := float64(x-128), float64(y-46)/1.6
			if dx*dx+dy*dy <= 24*24 {
				img.Set(x, y, white)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return fyne.NewStaticResource("inkbridge.png", buf.Bytes())
}

func roundedInside(x, y, x0, y0, x1, y1, r int) bool {
	if x < x0 || x >= x1 || y < y0 || y >= y1 {
		return false
	}
	cx := x0 + r
	if x < cx {
		cx = x0 + r
	} else if x > x1-r {
		cx = x1 - r
	} else {
		return true
	}
	cy := y0 + r
	if y > y1-r {
		cy = y1 - r
	} else if y >= y0+r {
		return true
	}
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func fillPoly(img *image.NRGBA, c color.NRGBA, points [][2]int) {
	minY, maxY := points[0][1], points[0][1]
	for _, p := range points {
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	for y := minY; y <= maxY; y++ {
		var xs []int
		for i := 0; i < len(points); i++ {
			a := points[i]
			b := points[(i+1)%len(points)]
			if (a[1] <= y && b[1] > y) || (b[1] <= y && a[1] > y) {
				x := a[0] + (y-a[1])*(b[0]-a[0])/(b[1]-a[1])
				xs = append(xs, x)
			}
		}
		for i := 0; i+1 < len(xs); i += 2 {
			start, end := xs[i], xs[i+1]
			if start > end {
				start, end = end, start
			}
			for x := start; x <= end; x++ {
				if x >= 0 && x < img.Bounds().Dx() {
					img.Set(x, y, c)
				}
			}
		}
	}
}

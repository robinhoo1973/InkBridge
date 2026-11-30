package gui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"fyne.io/fyne/v2"
)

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

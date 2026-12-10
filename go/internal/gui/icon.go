package gui

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

//go:embed assets/inkbridge.png
var appIconPNG []byte

// Monochrome mark for the macOS menu bar. Template icons let macOS invert
// the foreground for light/dark menu bars; the full-colour app tile turns
// into an unreadable dark square there.
//
//go:embed assets/inkbridge-tray.png
var trayIconPNG []byte

// X11 stores _NET_WM_ICON in one X request; a 256px icon exceeds the
// server request limit, so Linux gets a 128px window icon instead.
//
//go:embed assets/inkbridge-window.png
var windowIconPNG []byte

// Official service marks, used nominatively to identify the connected
// service. Cropped to circles so they sit cleanly on the 30px chip tile.
//
//go:embed assets/weread.png
var wereadIconPNG []byte

//go:embed assets/kindle.png
var kindleIconPNG []byte

var (
	cardIconMu    sync.Mutex
	cardIconCache = map[string]fyne.Resource{}

	countIconMu    sync.Mutex
	countIconCache = map[string]fyne.Resource{}

	statusIconMu    sync.Mutex
	statusIconCache = map[string]fyne.Resource{}
)

// statusIcon draws the small white glyph inside the WeRead/Kindle status
// chips. The chip fill carries the connected (brand color) or disconnected
// (gray) state, so the glyph stays white for contrast in both states.
func statusIcon(kind string, fill color.NRGBA) fyne.Resource {
	if kind == "" {
		return nil
	}
	fill.A = 0xff
	key := fmt.Sprintf("%s-%02x%02x%02x", kind, fill.R, fill.G, fill.B)
	statusIconMu.Lock()
	defer statusIconMu.Unlock()
	if res := statusIconCache[key]; res != nil {
		return res
	}
	var name string
	var mask []byte
	switch kind {
	case "weread":
		name, mask = "weread.png", wereadIconPNG
	case "kindle":
		name, mask = "kindle.png", kindleIconPNG
	case "kindlecloud":
		// The stock mark gives the tree and the reader the same weight, so at
		// 32px the canopy reads as the subject and the person disappears.
		// Keep the tree as context but dim it, leaving the reader at full
		// opacity in the dark service tone.
		res := kindleCloudMark(fill)
		if res != nil {
			statusIconCache[key] = res
		}
		return res
	case "kindledevice":
		res := kindleDeviceIcon(fill)
		if res != nil {
			statusIconCache[key] = res
		}
		return res
	case "cloud":
		res := countIcon("cloud", fill)
		if res != nil {
			res = padIconResource(res, 32, 4)
		}
		if res != nil {
			statusIconCache[key] = res
		}
		return res
	default:
		return nil
	}
	res := tintMask(name+"-"+key+".png", mask, fill)
	if res == nil {
		return nil
	}
	statusIconCache[key] = res
	return res
}

// tintMask recolors a white silhouette by its stored alpha. The service mark
// keeps its shape; connected/busy/error/off colors come from the shared status
// tone instead of a check badge.
// padIconResource keeps the 24px generated cloud glyph from filling the
// 32px chip tile. The hand-drawn service masks already contain padding.
func padIconResource(res fyne.Resource, size, inset int) fyne.Resource {
	if res == nil {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		return res
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			if x+inset < size && y+inset < size {
				dst.Set(x+inset, y+inset, src.At(x, y))
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return res
	}
	return fyne.NewStaticResource(res.Name()+"-pad", buf.Bytes())
}

func tintMask(name string, mask []byte, fill color.NRGBA) fyne.Resource {
	src, err := png.Decode(bytes.NewReader(mask))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{R: fill.R, G: fill.G, B: fill.B, A: uint8(a >> 8)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil
	}
	return fyne.NewStaticResource(name, buf.Bytes())
}

// kindleCloudMark keeps the Kindle "reader under the tree" mark but shifts
// the visual weight to the reader. The original mask paints canopy and person
// with the same alpha; at chip size the tree wins and the person is unclear.
// Pixels inside the reader's area stay opaque while the surrounding canopy
// is dimmed, so the silhouette reads as a person first and a tree second.
func kindleCloudMark(fill color.NRGBA) fyne.Resource {
	src, err := png.Decode(bytes.NewReader(kindleIconPNG))
	if err != nil {
		return nil
	}
	const (
		personX  = 34.0
		personY  = 44.0
		personRX = 13.0
		personRY = 18.0
		// Crop around the reader so the person, not the canopy, fills the
		// chip. The tree stays as context at the top and right.
		cropX, cropY, cropSize = 14, 18, 44
	)
	dst := image.NewNRGBA(image.Rect(0, 0, cropSize, cropSize))
	for y := cropY; y < cropY+cropSize; y++ {
		for x := cropX; x < cropX+cropSize; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			dx := (float64(x) - personX) / personRX
			dy := (float64(y) - personY) / personRY
			d := dx*dx + dy*dy
			weight := 0.30
			switch {
			case d <= 0.85:
				weight = 1
			case d < 1.6:
				weight = 1 - (d-0.85)/(1.6-0.85)*0.70
			}
			dst.SetNRGBA(x-cropX, y-cropY, color.NRGBA{
				R: fill.R, G: fill.G, B: fill.B,
				A: uint8(float64(a>>8) * weight),
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil
	}
	return fyne.NewStaticResource("kindle-cloud-focus.png", buf.Bytes())
}

// kindleDeviceIcon draws a small e-reader silhouette for the USB status
// chip: rounded body, cut-out screen, text lines and home button. It is
// deliberately distinct from the Kindle cloud logo.
func kindleDeviceIcon(fill color.NRGBA) fyne.Resource {
	const size = 64
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	set := func(x, y int, c color.NRGBA) {
		if x >= 0 && y >= 0 && x < size && y < size {
			img.SetNRGBA(x, y, c)
		}
	}
	clear := color.NRGBA{}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if roundedInside(x, y, 10, 4, 54, 60, 5) {
				set(x, y, fill)
			}
			if roundedInside(x, y, 16, 10, 48, 48, 2) {
				set(x, y, clear)
			}
			for _, ly := range []int{16, 23, 30} {
				if y == ly && x >= 20 && x <= 44 {
					set(x, y, fill)
				}
			}
			// Home button: cut a small hole in the lower bezel.
			dx, dy := x-32, y-54
			if dx*dx+dy*dy <= 4 {
				set(x, y, clear)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return fyne.NewStaticResource("kindle-device.png", buf.Bytes())
}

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

// cardIcon draws the small USB/Kindle badge used on cover cards, matching
// the rounded-square book icons.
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
	if len(appIconPNG) == 0 {
		return nil
	}
	return fyne.NewStaticResource("inkbridge.png", appIconPNG)
}

// windowIcon returns a size that fits the X11 _NET_WM_ICON request limit
// on Linux; other platforms keep the full app icon.
func windowIcon() fyne.Resource {
	if runtime.GOOS == "linux" && len(windowIconPNG) > 0 {
		return fyne.NewStaticResource("inkbridge-window.png", windowIconPNG)
	}
	return appIcon()
}

// trayIcon returns a template mark on macOS and the regular app icon
// elsewhere. The template resource type is what makes Fyne call
// SetTemplateIcon instead of SetIcon on the macOS status item.
func trayIcon() fyne.Resource {
	if runtime.GOOS != "darwin" || len(trayIconPNG) == 0 {
		return appIcon()
	}
	return theme.NewThemedResource(fyne.NewStaticResource("inkbridge-tray.png", trayIconPNG))
}

// syncBadgeIcon is the white two-arrow sync glyph used by the cover badge.
func syncBadgeIcon() fyne.Resource {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="#ffffff" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 8a8 8 0 0 0-14-2"/><path d="M5 3v5h5"/><path d="M4 16a8 8 0 0 0 14 2"/><path d="M19 21v-5h-5"/></g></svg>`
	return fyne.NewStaticResource("sync-badge.svg", []byte(svg))
}

// syncBusyIcon is the queued/running variant. Shape differs from the normal
// two-arrow badge so the state remains readable without color.
func syncBusyIcon() fyne.Resource {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="#ffffff"><circle cx="6" cy="12" r="2.2"/><circle cx="12" cy="12" r="2.2"/><circle cx="18" cy="12" r="2.2"/></g></svg>`
	return fyne.NewStaticResource("sync-busy.svg", []byte(svg))
}

// syncWarnIcon gives partial failure a shape, not just a red tint.
func syncWarnIcon() fyne.Resource {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round"><path d="M12 4v10"/><circle cx="12" cy="19" r="1.4" fill="#ffffff" stroke="none"/></g></svg>`
	return fyne.NewStaticResource("sync-warn.svg", []byte(svg))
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

var transportIconCache sync.Map // "kind-rrggbb" -> fyne.Resource

// transportIcon is the white silhouette used by the small delivery-origin
// badge on a cover: cloud for Amazon Send to Kindle, USB for a local copy.
func transportIcon(kind string, fill color.NRGBA) fyne.Resource {
	fill.A = 0xff
	key := fmt.Sprintf("%s-%02x%02x%02x", kind, fill.R, fill.G, fill.B)
	if v, ok := transportIconCache.Load(key); ok {
		return v.(fyne.Resource)
	}
	if kind == "cloud" {
		res := statusIcon("cloud", fill)
		if res != nil {
			transportIconCache.Store(key, res)
		}
		return res
	}
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	set := func(x, y int) {
		if x >= 0 && y >= 0 && x < size && y < size {
			img.SetNRGBA(x, y, fill)
		}
	}
	disk := func(cx, cy, r int) {
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				dx, dy := x-cx, y-cy
				if dx*dx+dy*dy <= r*r {
					set(x, y)
				}
			}
		}
	}
	line := func(x0, y0, x1, y1 int) {
		steps := absDiff(x1 - x0)
		if d := absDiff(y1 - y0); d > steps {
			steps = d
		}
		if steps == 0 {
			set(x0, y0)
			return
		}
		for i := 0; i <= steps; i++ {
			x := x0 + (x1-x0)*i/steps
			y := y0 + (y1-y0)*i/steps
			set(x, y)
			set(x+1, y)
		}
	}
	// USB trident: top arrow, stem, left circle, right square, base.
	line(16, 9, 16, 25)
	for y := 5; y <= 11; y++ {
		half := (y - 5) / 2
		for x := 16 - half; x <= 16+half; x++ {
			set(x, y)
		}
	}
	line(16, 18, 10, 14)
	line(10, 14, 10, 12)
	line(16, 18, 23, 14)
	line(23, 14, 23, 12)
	disk(10, 10, 2)
	for y := 9; y <= 13; y++ {
		for x := 22; x <= 26; x++ {
			set(x, y)
		}
	}
	disk(16, 26, 2)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	res := fyne.NewStaticResource("usb-"+key+".png", buf.Bytes())
	transportIconCache.Store(key, res)
	return res
}

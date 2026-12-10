package gui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type cloudStepState int

const (
	cloudStepPending cloudStepState = iota
	cloudStepActive
	cloudStepDone
	cloudStepError
)

type cloudStepTile struct {
	bg    *canvas.Rectangle
	icon  *canvas.Image
	label *widget.Label
	base  fyne.Resource
}

type cloudStepper struct {
	tiles    [3]*cloudStepTile
	segments [3]*canvas.Rectangle
}

func newCloudStepper() *cloudStepper {
	s := &cloudStepper{}
	bases := []fyne.Resource{
		theme.LoginIcon(),
		theme.AccountIcon(),
		statusIcon("cloud", cloudAccent()),
	}
	labels := []string{"打开授权页", "浏览器登录", "完成连接"}
	for i := range s.tiles {
		bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
		bg.CornerRadius = 10
		icon := canvas.NewImageFromResource(bases[i])
		icon.FillMode = canvas.ImageFillContain
		icon.SetMinSize(fyne.NewSize(26, 26))
		label := widget.NewLabel(labels[i])
		label.Alignment = fyne.TextAlignCenter
		label.SizeName = theme.SizeNameCaptionText
		tile := &cloudStepTile{bg: bg, icon: icon, label: label, base: bases[i]}
		s.tiles[i] = tile
		s.tiles[i].setState(cloudStepPending)
	}
	for i := range s.segments {
		s.segments[i] = canvas.NewRectangle(theme.Color(theme.ColorNameDisabled))
		s.segments[i].SetMinSize(fyne.NewSize(1, 4))
	}
	return s
}

func (s *cloudStepper) Object() fyne.CanvasObject {
	tiles := container.NewGridWithColumns(3)
	for _, tile := range s.tiles {
		tiles.Add(container.NewStack(tile.bg, container.NewPadded(container.NewVBox(
			container.NewCenter(tile.icon),
			tile.label,
		))))
	}
	segments := container.NewGridWithColumns(3)
	for _, seg := range s.segments {
		segments.Add(seg)
	}
	return container.NewVBox(tiles, container.NewPadded(segments))
}

// Advance makes index the active step and marks every earlier step done.
func (s *cloudStepper) Advance(index int) {
	if s == nil {
		return
	}
	if index < 0 {
		index = 0
	}
	if index > 2 {
		index = 2
	}
	for i, tile := range s.tiles {
		switch {
		case i < index:
			tile.setState(cloudStepDone)
		case i == index:
			tile.setState(cloudStepActive)
		default:
			tile.setState(cloudStepPending)
		}
	}
	s.refreshSegments(index)
}

func (s *cloudStepper) Fail(index int) {
	if s == nil {
		return
	}
	if index < 0 || index > 2 {
		return
	}
	s.tiles[index].setState(cloudStepError)
	s.refreshSegments(index)
}

func (s *cloudStepper) Complete() {
	if s == nil {
		return
	}
	for _, tile := range s.tiles {
		tile.setState(cloudStepDone)
	}
	for _, seg := range s.segments {
		seg.FillColor = theme.Color(theme.ColorNameSuccess)
		seg.Refresh()
	}
}

func (s *cloudStepper) refreshSegments(active int) {
	for i, seg := range s.segments {
		switch {
		case i < active:
			seg.FillColor = theme.Color(theme.ColorNameSuccess)
		case i == active:
			seg.FillColor = theme.Color(theme.ColorNamePrimary)
		default:
			seg.FillColor = theme.Color(theme.ColorNameDisabled)
		}
		seg.Refresh()
	}
}

func (t *cloudStepTile) setState(state cloudStepState) {
	var fill color.Color
	var stroke color.Color
	var icon fyne.Resource
	t.label.Importance = widget.LowImportance
	switch state {
	case cloudStepActive:
		fill = cloudTint(theme.Color(theme.ColorNamePrimary), 0x30)
		stroke = theme.Color(theme.ColorNamePrimary)
		icon = t.base
		t.label.Importance = widget.MediumImportance
	case cloudStepDone:
		fill = cloudTint(theme.Color(theme.ColorNameSuccess), 0x24)
		stroke = theme.Color(theme.ColorNameSuccess)
		icon = theme.ConfirmIcon()
	case cloudStepError:
		fill = cloudTint(theme.Color(theme.ColorNameError), 0x28)
		stroke = theme.Color(theme.ColorNameError)
		icon = theme.WarningIcon()
	default:
		fill = theme.Color(theme.ColorNameInputBackground)
		stroke = color.Transparent
		icon = t.base
	}
	t.bg.FillColor = fill
	t.bg.StrokeColor = stroke
	t.bg.StrokeWidth = 1
	t.bg.Refresh()
	t.icon.Resource = icon
	t.icon.Translucency = 0
	t.icon.Refresh()
	t.label.Refresh()
}

func cloudTint(c color.Color, alpha uint8) color.Color {
	n := nrgba(c)
	n.A = alpha
	return n
}

// vCenterLayout keeps the child at full available width (so labels still
// wrap) and centers it vertically in the row.
type vCenterLayout struct{}

func (vCenterLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		if !o.Visible() {
			continue
		}
		h := o.MinSize().Height
		o.Resize(fyne.NewSize(size.Width, h))
		o.Move(fyne.NewPos(0, (size.Height-h)/2))
	}
}

func (vCenterLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var w, h float32
	for _, o := range objects {
		if !o.Visible() {
			continue
		}
		m := o.MinSize()
		w = fyne.Max(w, m.Width)
		h = fyne.Max(h, m.Height)
	}
	return fyne.NewSize(w, h)
}

func vCenter(obj fyne.CanvasObject) fyne.CanvasObject {
	return container.New(vCenterLayout{}, obj)
}

func cloudInfoRow(icon fyne.Resource, text *widget.Label) fyne.CanvasObject {
	img := canvas.NewImageFromResource(icon)
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(18, 18))
	text.SizeName = theme.SizeNameCaptionText
	// The text row is ~34px tall; vCenter keeps the 22px glyph on the same
	// optical line instead of pinning it to the top edge.
	return container.NewBorder(nil, nil,
		vCenter(container.NewGridWrap(fyne.NewSize(22, 22), img)), nil, vCenter(text))
}

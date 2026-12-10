package gui

import "fyne.io/fyne/v2"

// coverGridLayout lays cards in equal-width columns that fill the available
// width, avoiding the right-hand gap of GridWrap.
type coverGridLayout struct {
	minWidth float32
	height   float32
	gap      float32

	// width is the last laid-out width. MinSize uses it to report the real
	// row count so a VScroll content does not reserve one column's worth of
	// empty scroll range (the old MinSize always assumed a single column).
	width float32
}

func (l *coverGridLayout) columns(width float32) int {
	if width <= 0 {
		return 1
	}
	cols := int((width + l.gap) / (l.minWidth + l.gap))
	if cols < 1 {
		return 1
	}
	return cols
}

func (l *coverGridLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	l.width = size.Width
	if len(objects) == 0 {
		return
	}
	cols := l.columns(size.Width)
	cell := (size.Width - l.gap*float32(cols-1)) / float32(cols)
	if cell < 1 {
		cell = 1
	}
	for i, obj := range objects {
		row := i / cols
		col := i % cols
		obj.Resize(fyne.NewSize(cell, l.height))
		obj.Move(fyne.NewPos(float32(col)*(cell+l.gap), float32(row)*(l.height+l.gap)))
	}
}

func (l *coverGridLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) == 0 {
		return fyne.NewSize(l.minWidth, 0)
	}
	cols := l.columns(l.width)
	rows := (len(objects) + cols - 1) / cols
	return fyne.NewSize(l.minWidth, float32(rows)*l.height+float32(rows-1)*l.gap)
}

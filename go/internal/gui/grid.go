package gui

import "fyne.io/fyne/v2"

// coverGridLayout lays cards in equal-width columns that fill the available
// width, avoiding the right-hand gap of GridWrap.
type coverGridLayout struct {
	minWidth float32
	height   float32
	gap      float32
}

func (l *coverGridLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	cols := int((size.Width + l.gap) / (l.minWidth + l.gap))
	if cols < 1 {
		cols = 1
	}
	cell := (size.Width - l.gap*float32(cols-1)) / float32(cols)
	if cell < 1 {
		cell = 1
	}
	for i, obj := range objects {
		row := i / cols
		col := i % cols
		remaining := len(objects) - row*cols
		rowCount := cols
		if remaining < rowCount {
			rowCount = remaining
		}
		// A short last row is centered instead of left-aligned, which avoids
		// a permanent right-hand hole when the book count is not a multiple
		// of the column count. Full rows keep the full available width.
		rowWidth := float32(rowCount)*cell + float32(rowCount-1)*l.gap
		start := (size.Width - rowWidth) / 2
		if start < 0 {
			start = 0
		}
		obj.Resize(fyne.NewSize(cell, l.height))
		obj.Move(fyne.NewPos(start+float32(col)*(cell+l.gap), float32(row)*(l.height+l.gap)))
	}
}

func (l *coverGridLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) == 0 {
		return fyne.NewSize(l.minWidth, 0)
	}
	cols := 1
	rows := (len(objects) + cols - 1) / cols
	return fyne.NewSize(l.minWidth, float32(rows)*l.height+float32(rows-1)*l.gap)
}

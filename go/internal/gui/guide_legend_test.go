package gui

import (
	"image/color"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
)

func TestGuideLegendRowKeepsCellsUnclipped(t *testing.T) {
	icon := canvas.NewRectangle(color.Transparent)
	icon.SetMinSize(fyne.NewSize(40, 40))
	cells := []fyne.CanvasObject{
		guideLegendCell(icon, "– 未连接"),
		guideLegendCell(icon, "✓ 已连接"),
		guideLegendCell(icon, "… 连接中"),
		guideLegendCell(icon, "! 失败"),
	}
	row := guideLegendRow(guideLegendRowHeight, cells...)
	min := row.MinSize()
	row.Resize(fyne.NewSize(388, min.Height))

	for i, cell := range cells {
		if cell.Size().Height+0.5 < cell.MinSize().Height {
			t.Fatalf("cell %d height %.1f below min %.1f", i, cell.Size().Height, cell.MinSize().Height)
		}
		if math.Abs(float64(cell.Size().Width-guideLegendCellWidth)) > 0.5 {
			t.Fatalf("cell %d width = %.1f, want %.1f", i, cell.Size().Width, guideLegendCellWidth)
		}
	}
	// Four 90px cells plus three 6px gaps leave 5px on each side of a 388px
	// card content area; the row must center rather than stretch.
	if got := cells[0].Position().X; math.Abs(float64(got-5)) > 0.5 {
		t.Fatalf("first cell x = %.1f, want 5", got)
	}
}

//go:build e2e

package gui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

var e2eConfirm fyne.CanvasObject

func init() {
	confirmDialogImpl = func(title, message string, callback func(bool), parent fyne.Window) {
		var dlg *dialog.CustomDialog
		yes := widget.NewButton("确认", func() {
			if dlg != nil {
				dlg.Hide()
			}
			callback(true)
		})
		no := widget.NewButton("取消", func() {
			if dlg != nil {
				dlg.Hide()
			}
			callback(false)
		})
		e2eConfirm = yes
		content := container.NewVBox(dialogBody(message), container.NewHBox(no, yes))
		dlg = dialog.NewCustomWithoutButtons(title, content, parent)
		dlg.Show()
	}
}

func e2eConfirmWidget() fyne.CanvasObject { return e2eConfirm }

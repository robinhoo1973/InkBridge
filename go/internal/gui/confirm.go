package gui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Fyne's stock dialogs follow the OS locale and ship no Chinese translation,
// so Chinese prompts were paired with English "Yes"/"No"/"OK" buttons.

const (
	dialogWidth       = float32(460)
	dialogLineRunes   = 22
	dialogLineHeight  = float32(20)
	dialogBodyPadding = float32(4)
)

// dialogBody wraps a message label in a fixed-width cell. A wrapped label on
// its own reports a narrow MinSize, which makes stock dialogs a tall column;
// resolving the size before Show also avoids a Fyne overlay bug where
// resizing a visible dialog leaves its buttons unclickable.
func dialogBody(message string) fyne.CanvasObject {
	label := widget.NewLabel(message)
	label.Wrapping = fyne.TextWrapWord
	// Explicit newlines force a row even when the whole message would fit in
	// fewer wrapped lines, so estimate each paragraph instead of the total.
	lines := 0
	for _, paragraph := range strings.Split(message, "\n") {
		n := (len([]rune(paragraph)) + dialogLineRunes - 1) / dialogLineRunes
		if n < 1 {
			n = 1
		}
		lines += n
	}
	if lines > 24 {
		lines = 24
	}
	height := float32(lines)*dialogLineHeight + dialogBodyPadding
	return container.NewGridWrap(fyne.NewSize(dialogWidth, height), label)
}

// confirmDialog matches Fyne's ShowConfirm but keeps the action labels in
// Chinese.
var confirmDialogImpl = func(title, message string, callback func(bool), parent fyne.Window) {
	dialog.NewCustomConfirm(title, "确认", "取消", dialogBody(message), callback, parent).Show()
}

func confirmDialog(title, message string, callback func(bool), parent fyne.Window) {
	confirmDialogImpl(title, message, callback, parent)
}

type dialogChoice struct {
	label string
	value int
}

// confirmChoices shows a message with explicit buttons. The dialog closes
// before callback runs so the callback can open another dialog or mutate the
// underlying sheet without leaving a modal behind.
func confirmChoices(title, message string, choices []dialogChoice, callback func(int), parent fyne.Window) {
	var dlg *dialog.CustomDialog
	buttons := make([]fyne.CanvasObject, 0, len(choices))
	for _, choice := range choices {
		value := choice.value
		btn := widget.NewButton(choice.label, func() {
			if dlg != nil {
				dlg.Hide()
			}
			callback(value)
		})
		buttons = append(buttons, btn)
	}
	content := container.NewVBox(dialogBody(message), container.NewHBox(buttons...))
	dlg = dialog.NewCustomWithoutButtons(title, content, parent)
	dlg.Show()
}

// showInformation matches Fyne's ShowInformation with a Chinese dismiss label.
func showInformation(title, message string, parent fyne.Window) {
	dialog.NewCustom(title, "知道了", dialogBody(message), parent).Show()
}

// showErrorDialog matches Fyne's ShowError with a Chinese title and dismiss
// label.
func showErrorDialog(err error, parent fyne.Window) {
	if err == nil {
		return
	}
	dialog.NewCustom("操作失败", "知道了", dialogBody(err.Error()), parent).Show()
}

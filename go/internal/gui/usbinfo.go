package gui

import (
	"context"
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// showUSBInfo is the USB status chip's detail surface. Stats are read in a
// background goroutine; the dialog opens immediately so a slow or stalled
// volume never freezes the window. Every result is checked against the root,
// catalog generation and account before it is painted.
func (u *ui) showUSBInfo() {
	if u == nil || u.win == nil {
		return
	}
	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	status.Importance = widget.LowImportance

	usedValue := widget.NewLabel("—")
	freeValue := widget.NewLabel("—")
	totalValue := widget.NewLabel("—")
	spaceBar := widget.NewProgressBar()
	spaceBar.Hide()

	weReadValue := widget.NewLabel("—")
	otherValue := widget.NewLabel("—")
	docsValue := widget.NewLabel("—")
	sidecarValue := widget.NewLabel("—")
	clippingsValue := widget.NewLabel("—")
	mountValue := widget.NewLabel("—")
	mountValue.Wrapping = fyne.TextWrapWord
	volumeValue := widget.NewLabel("—")
	warn := widget.NewLabel("")
	warn.Wrapping = fyne.TextWrapWord
	warn.Importance = widget.WarningImportance

	var dlg *dialog.CustomDialog
	var refresh *widget.Button
	var load func()
	var cancelScan context.CancelFunc
	closed := false
	loading := false
	scanGen := 0

	storagePanel := cloudPanel(container.NewVBox(
		sectionTitle(theme.StorageIcon(), "存储空间"),
		container.NewGridWithColumns(3,
			usbMetric("已用", usedValue),
			usbMetric("可用", freeValue),
			usbMetric("总容量", totalValue),
		),
		spaceBar,
		widget.NewLabelWithStyle("设备文件系统报告，已用空间包含系统与其他文件。", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
		warn,
	))
	booksPanel := cloudPanel(container.NewVBox(
		sectionTitle(theme.DocumentIcon(), "文档"),
		container.NewGridWithColumns(3,
			usbMetric("微信读书同步", weReadValue),
			usbMetric("其他文档", otherValue),
			usbMetric("文档总数", docsValue),
		),
		widget.NewLabelWithStyle("按 documents 顶层文档文件计数；.sdr 不计入；其他文档含购买/手动复制。", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
	))
	devicePanel := cloudPanel(container.NewVBox(
		sectionTitle(statusIcon("kindledevice", color.NRGBA{R: 0x0f, G: 0x76, B: 0x6e, A: 0xff}), "设备"),
		usbInfoRow("卷标", volumeValue),
		usbInfoRow("挂载点", mountValue),
		usbInfoRow("阅读进度目录", sidecarValue),
		usbInfoRow("My Clippings.txt", clippingsValue),
	))
	refresh = widget.NewButtonWithIcon("刷新", theme.ViewRefreshIcon(), func() {
		if !loading {
			load()
		}
	})
	refresh.Importance = widget.LowImportance
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	closeBtn.Importance = widget.LowImportance
	accent := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	accent.SetMinSize(fyne.NewSize(1, 3))
	top := container.NewBorder(nil, nil, nil, container.NewHBox(refresh, closeBtn),
		usbHeader("Kindle USB", "已连接时的本地文档与空间概况"))
	// Keep the body scrollable so a 600px-tall remote desktop session can
	// still reach every metric; the header/actions stay pinned.
	body := container.NewVBox(status, storagePanel, booksPanel, devicePanel)
	scroll := container.NewVScroll(body)
	scroll.SetMinSize(fyne.NewSize(620, 430))
	content := container.NewPadded(container.NewVBox(accent, top, scroll))
	dlg = dialog.NewCustomWithoutButtons("", content, u.win)
	dlg.Resize(fyne.NewSize(660, 610))
	dlg.SetOnClosed(func() {
		closed = true
		if cancelScan != nil {
			cancelScan()
			cancelScan = nil
		}
	})

	reset := func() {
		volumeValue.SetText("—")
		mountValue.SetText("—")
		usedValue.SetText("—")
		freeValue.SetText("—")
		totalValue.SetText("—")
		spaceBar.Hide()
		weReadValue.SetText("—")
		otherValue.SetText("—")
		docsValue.SetText("—")
		sidecarValue.SetText("—")
		clippingsValue.SetText("—")
		warn.SetText("")
	}

	update := func(s usbStats) {
		volumeValue.SetText(usbVolumeLabel(s.Root))
		mountValue.SetText(s.Root)
		statusText := "已连接 · 快照 " + s.SampledAt.Format("15:04:05")
		if s.SpaceErr != nil {
			usedValue.SetText("—")
			freeValue.SetText("—")
			totalValue.SetText("—")
			spaceBar.Hide()
			statusText = "已连接 · 存储空间不可读"
			warn.SetText("无法读取存储空间：" + s.SpaceErr.Error())
		} else {
			used, total, free := usbSpaceSummary(s)
			usedValue.SetText(used)
			freeValue.SetText(free)
			totalValue.SetText(total)
			if s.TotalBytes > 0 {
				spaceBar.SetValue(float64(s.UsedBytes) / float64(s.TotalBytes))
				spaceBar.Show()
			} else {
				spaceBar.Hide()
			}
		}
		weReadValue.SetText(fmt.Sprintf("%d", s.DocsWeRead))
		otherValue.SetText(fmt.Sprintf("%d", s.DocsOther))
		docsValue.SetText(fmt.Sprintf("%d", s.DocsWeRead+s.DocsOther))
		sidecarValue.SetText(fmt.Sprintf("%d 个 .sdr", s.Sidecars))
		if s.Clippings {
			clippingsValue.SetText("存在 · " + formatBytes(uint64(s.ClippingsSz)))
		} else {
			clippingsValue.SetText("未找到")
		}
		if s.ScanErr != nil {
			statusText += " · 部分读取失败"
			warn.SetText("部分文档读取失败，结果可能不完整：" + s.ScanErr.Error())
		} else if s.SpaceErr == nil && s.TotalBytes > 0 && s.FreeBytes < 256<<20 {
			warn.SetText("可用空间不足 256 MB，建议清理其他文档或扩展存储。")
		} else if s.SpaceErr == nil {
			warn.SetText("")
		}
		if s.ReadOnly {
			readOnly := "Kindle 卷为只读：无法写入书目、.sdr 进度或 My Clippings.txt。请检查 USB 连接模式或磁盘写保护。"
			if warn.Text != "" {
				readOnly = warn.Text + "；" + readOnly
			}
			warn.SetText(readOnly)
			statusText += " · 只读"
		}
		status.SetText(statusText)
		storagePanel.Refresh()
		booksPanel.Refresh()
		devicePanel.Refresh()
	}

	load = func() {
		if closed || loading {
			return
		}
		if cancelScan != nil {
			cancelScan()
			cancelScan = nil
		}
		loading = true
		scanGen++
		gen := scanGen
		refresh.Disable()
		reset()
		status.SetText("正在读取 Kindle USB 设备…")
		root := u.svc.RootPath()
		if root == "" {
			status.SetText("Kindle USB 未连接。请用 USB 连接并解锁 Kindle。")
			loading = false
			refresh.Enable()
			return
		}
		paths := usbShelfPaths(u.catalog)
		catalogGen := u.catalogGen.Load()
		account := u.svc.AccountVID()
		ctx, cancel := context.WithCancel(context.Background())
		cancelScan = cancel
		go func() {
			s := readUSBStats(ctx, root, paths)
			fyne.Do(func() {
				if closed || gen != scanGen {
					return
				}
				// This is still the current scan, so it owns loading/refresh
				// even when its data is too old to show. Reset those first:
				// returning early on the freshness guards below used to leave
				// the dialog stuck on "正在读取" with the Refresh button
				// disabled until it was closed and reopened.
				cancelScan = nil
				loading = false
				refresh.Enable()
				if u.svc.RootPath() != root || u.catalogGen.Load() != catalogGen || u.svc.AccountVID() != account {
					status.SetText("设备或书架状态已变化，请点刷新重新读取。")
					return
				}
				update(s)
			})
		}()
	}

	dlg.Show()
	load()
}

func usbMetric(label string, value *widget.Label) fyne.CanvasObject {
	value.SizeName = theme.SizeNameSubHeadingText
	value.TextStyle = fyne.TextStyle{Bold: true}
	labelWidget := widget.NewLabel(label)
	labelWidget.SizeName = theme.SizeNameCaptionText
	labelWidget.Importance = widget.LowImportance
	return container.NewVBox(value, labelWidget)
}

func usbInfoRow(label string, value *widget.Label) fyne.CanvasObject {
	labelWidget := widget.NewLabel(label)
	labelWidget.SizeName = theme.SizeNameCaptionText
	labelWidget.Importance = widget.LowImportance
	return container.NewBorder(nil, nil, labelWidget, nil, value)
}

func usbHeader(title, subtitle string) fyne.CanvasObject {
	return sectionHeader(statusIcon("kindledevice", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}), hex("#0f766e"), title, subtitle)
}

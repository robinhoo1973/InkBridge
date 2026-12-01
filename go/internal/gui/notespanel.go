package gui

import (
	"context"
	"fmt"
	"image/color"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// notesPanel is the in-window cloud/local notes browser. It is deliberately a
// read-first surface: opening it never uploads or rewrites the book.
type notesPanel struct {
	u *ui

	overlay   fyne.CanvasObject
	scrim     *canvas.Rectangle
	bg        *canvas.Rectangle
	drawer    *fyne.Container
	title     *widget.Label
	meta      *widget.Label
	status    *widget.Label
	summary   *widget.Label
	tabs      *container.AppTabs
	weTab     *container.TabItem
	pubTab    *container.TabItem
	kdTab     *container.TabItem
	mgTab     *container.TabItem
	weBox     *fyne.Container
	pubBox    *fyne.Container
	kdBox     *fyne.Container
	mgBox     *fyne.Container
	pullBtn   *widget.Button
	exportBtn *widget.Button
	bookBtn   *widget.Button
	uploadBtn *widget.Button

	book      *model.Book
	anns      []model.Annotation
	public    []model.Annotation
	publicErr string
	kindle    []*model.Clipping
	selected  map[string]bool
	gen       atomic.Int64
	busy      bool
}

func (u *ui) buildNotesPanel() {
	p := &notesPanel{u: u, selected: map[string]bool{}}
	p.scrim = canvas.NewRectangle(color.NRGBA{R: 2, G: 6, B: 23, A: 150})
	p.bg = canvas.NewRectangle(theme.Color(theme.ColorNameBackground))

	p.title = widget.NewLabelWithStyle("笔记", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	p.meta = widget.NewLabel("")
	p.status = widget.NewLabel("")
	p.status.Wrapping = fyne.TextWrapWord
	p.summary = widget.NewLabel("")

	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), u.hideNotes)
	closeBtn.Importance = widget.LowImportance
	head := container.NewHBox(container.NewVBox(p.title, p.meta), layout.NewSpacer(), container.NewGridWrap(fyne.NewSize(32, 32), closeBtn))

	p.weBox = container.NewVBox()
	p.pubBox = container.NewVBox()
	p.kdBox = container.NewVBox()
	p.mgBox = container.NewVBox()
	p.weTab = container.NewTabItem("微信读书", container.NewPadded(container.NewVScroll(p.weBox)))
	p.pubTab = container.NewTabItem("书友", container.NewPadded(container.NewVScroll(p.pubBox)))
	p.kdTab = container.NewTabItem("Kindle", container.NewPadded(container.NewVScroll(p.kdBox)))
	p.mgTab = container.NewTabItem("合并", container.NewPadded(container.NewVScroll(p.mgBox)))
	p.tabs = container.NewAppTabs(p.weTab, p.pubTab, p.kdTab, p.mgTab)

	p.pullBtn = widget.NewButtonWithIcon("拉取笔记", theme.DownloadIcon(), func() { u.pullNotes(p) })
	p.exportBtn = widget.NewButtonWithIcon("导出", theme.ContentCopyIcon(), func() { u.exportNotes(p) })
	p.bookBtn = widget.NewButtonWithIcon("拉到 Kindle", theme.UploadIcon(), func() { u.sendNotesBook(p) })
	p.bookBtn.Importance = widget.HighImportance
	p.uploadBtn = widget.NewButtonWithIcon("上传 Kindle 笔记", theme.UploadIcon(), func() {
		if p.book != nil {
			u.toggleNotes(p.book)
		}
	})

	tools := container.NewHBox(p.pullBtn, p.exportBtn, widget.NewSeparator(), p.bookBtn, p.uploadBtn)
	foot := container.NewVBox(
		p.summary,
		widget.NewSeparator(),
		tools,
		p.status,
	)
	body := container.NewBorder(container.NewPadded(head), container.NewPadded(foot), nil, nil, p.tabs)

	p.drawer = container.NewStack(p.bg, body)
	// A fixed-width layout keeps the drawer at 520px while Border stretches
	// it to the full body height. A GridWrap would pin the height too.
	right := container.NewBorder(nil, nil, nil, container.New(&notesDrawerLayout{width: 520}, p.drawer), nil)
	p.overlay = container.NewStack(p.scrim, right)
	p.overlay.Hide()

	u.notes = p
}

type notesDrawerLayout struct{ width float32 }

func (l *notesDrawerLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	size := fyne.NewSize(l.width, 0)
	for _, o := range objects {
		if min := o.MinSize(); min.Height > size.Height {
			size.Height = min.Height
		}
	}
	return size
}

func (l *notesDrawerLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		o.Move(fyne.NewPos(0, 0))
		o.Resize(fyne.NewSize(l.width, size.Height))
	}
}

func (u *ui) notesPanel() *notesPanel { return u.notes }

func (u *ui) showNotes(b *model.Book) {
	if b == nil || u.notes == nil {
		return
	}
	p := u.notes
	gen := p.gen.Add(1)
	p.book = b
	p.kindle = u.svc.KindleNotes(b)
	p.title.SetText(b.Title)
	p.meta.SetText(b.Author)
	p.status.SetText("正在读取本地笔记缓存…")
	p.summary.SetText("")
	p.selected = map[string]bool{}
	p.anns = nil
	p.public = nil
	p.publicErr = ""
	u.renderNotes(p)
	p.overlay.Show()
	p.overlay.Refresh()

	go func() {
		anns, err := u.svc.CachedNotes(b)
		public, pubErr := u.svc.CachedPublicNotes(b)
		fyne.Do(func() {
			if p.gen.Load() != gen {
				return
			}
			if err != nil {
				p.status.SetText("读取笔记缓存失败：" + err.Error())
				return
			}
			p.anns = anns
			p.public = public
			p.publicErr = ""
			if pubErr != nil {
				p.publicErr = pubErr.Error()
			}
			b.PublicNotes = len(public)
			p.selected = map[string]bool{}
			for _, a := range anns {
				if a.Uploadable() {
					p.selected[a.Key] = true
				}
			}
			switch {
			case len(anns) == 0 && len(public) == 0:
				p.status.SetText("尚未拉取微信读书笔记。点“拉取笔记”获取我的笔记与书友公开内容。")
			case len(public) == 0 && pubErr != nil:
				p.status.SetText(fmt.Sprintf("本地缓存 %d 条我的笔记；读取书友缓存失败：%v", len(anns), pubErr))
			default:
				p.status.SetText(fmt.Sprintf("本地缓存 %d 条我的笔记 · %d 条书友公开内容", len(anns), len(public)))
			}
			u.renderNotes(p)
		})
	}()
}

func (u *ui) hideNotes() {
	if u.notes != nil {
		u.notes.gen.Add(1)
		u.notes.overlay.Hide()
	}
}

// showSyncCenter lists books with either cloud or Kindle notes. It is an
// overview, not a second upload button: every row opens the read-first panel,
// where pull and upload remain separate actions.
func (u *ui) showSyncCenter() {
	rows := container.NewVBox()
	var dlg *dialog.CustomDialog
	count := 0
	for _, b := range u.catalog {
		// Any book on the WeRead shelf may have cloud notes that have not
		// been pulled yet, so the center must not require a local cache hit.
		if !b.InWeRead && b.NotesCount == 0 && b.WereadNotes == 0 && b.PublicNotes == 0 && len(b.NewNotes) == 0 {
			continue
		}
		count++
		book := b
		open := widget.NewButton("打开笔记", func() {
			if dlg != nil {
				dlg.Hide()
			}
			u.showNotes(book)
		})
		meta := fmt.Sprintf("Kindle %d 条", b.NotesCount)
		if b.WereadNotes > 0 {
			meta += fmt.Sprintf("  ·  微信读书缓存 %d 条", b.WereadNotes)
		}
		if b.PublicNotes > 0 {
			meta += fmt.Sprintf("  ·  书友公开 %d 条（只读）", b.PublicNotes)
		}
		if len(b.NewNotes) > 0 {
			meta += fmt.Sprintf("  ·  待上传 %d 条", len(b.NewNotes))
		}
		title := widget.NewLabelWithStyle(b.Title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		metaLabel := widget.NewLabel(meta)
		row := container.NewBorder(nil, nil, nil, open, container.NewVBox(title, metaLabel))
		rows.Add(row)
		rows.Add(widget.NewSeparator())
	}
	if count == 0 {
		rows.Add(widget.NewLabel("还没有笔记。\n在微信读书里划线，或在 Kindle 原生阅读器里写笔记后再来。"))
	}
	hint := widget.NewLabel("拉取只写本地；上传 Kindle 笔记会写入微信读书账号，需在笔记面板里二次确认。")
	hint.Wrapping = fyne.TextWrapWord
	content := container.NewBorder(hint, nil, nil, nil, container.NewVScroll(rows))
	content.Resize(fyne.NewSize(720, 420))
	dlg = dialog.NewCustom("笔记同步中心", "关闭", content, u.win)
	dlg.Resize(fyne.NewSize(760, 520))
	dlg.Show()
}

func (u *ui) showNotesForSelected() {
	if u.selected == nil {
		dialog.ShowInformation("没有选中的书", "先选择一本书，再打开笔记。", u.win)
		return
	}
	u.showNotes(u.selected)
}

func (u *ui) pullNotes(p *notesPanel) {
	if p.book == nil || p.busy {
		return
	}
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "请先扫码登录，再拉取笔记。", u.win)
		return
	}
	p.busy = true
	p.publicErr = ""
	p.status.SetText("正在从微信读书拉取我的笔记与书友公开内容…")
	u.setNotesBusy(p, true)
	book := p.book
	gen := p.gen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		anns, pullErr := u.svc.PullNotes(ctx, book)
		public, pubErr := u.svc.PullPublicNotes(ctx, book)
		fyne.Do(func() {
			if p.gen.Load() != gen {
				return
			}
			p.busy = false
			u.setNotesBusy(p, false)
			var parts []string
			if pullErr == nil {
				p.anns = anns
				p.selected = map[string]bool{}
				for _, a := range anns {
					if a.Uploadable() {
						p.selected[a.Key] = true
					}
				}
				book.WereadNotes = len(anns)
				parts = append(parts, fmt.Sprintf("我的笔记 %d 条", len(anns)))
			} else {
				parts = append(parts, "我的笔记失败："+pullErr.Error())
			}
			if pubErr == nil || len(public) > 0 {
				p.public = public
				book.PublicNotes = len(public)
				parts = append(parts, fmt.Sprintf("书友公开内容 %d 条", len(public)))
			}
			if pubErr != nil {
				p.publicErr = pubErr.Error()
				parts = append(parts, "书友内容警告："+pubErr.Error())
			}
			parts = append(parts, "原书未修改")
			p.status.SetText(strings.Join(parts, " · "))
			u.renderNotes(p)
			u.refreshCatalog(false)
		})
	}()
}

// pullPublicNotes is the retry path for the read-only public tab.
func (u *ui) pullPublicNotes(p *notesPanel) {
	if p.book == nil || p.busy {
		return
	}
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "请先扫码登录，再拉取书友内容。", u.win)
		return
	}
	p.busy = true
	p.publicErr = ""
	p.status.SetText("正在拉取书友公开内容…")
	u.setNotesBusy(p, true)
	book := p.book
	gen := p.gen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		public, err := u.svc.PullPublicNotes(ctx, book)
		fyne.Do(func() {
			if p.gen.Load() != gen {
				return
			}
			p.busy = false
			u.setNotesBusy(p, false)
			if err != nil {
				p.publicErr = err.Error()
				p.status.SetText("拉取书友内容警告：" + err.Error())
				if len(public) == 0 {
					u.renderNotes(p)
					return
				}
			}
			p.public = public
			book.PublicNotes = len(public)
			if err != nil {
				p.status.SetText(fmt.Sprintf("已拉取 %d 条书友公开内容；警告：%v", len(public), err))
			} else {
				p.status.SetText(fmt.Sprintf("已拉取 %d 条书友公开内容（只读）", len(public)))
			}
			u.renderNotes(p)
			u.refreshCatalog(false)
		})
	}()
}

func (u *ui) exportNotes(p *notesPanel) {
	if p.book == nil || len(p.anns) == 0 {
		p.status.SetText("没有可导出的微信读书笔记")
		return
	}
	out, err := u.svc.ExportCachedNotes(p.book, p.anns)
	if err != nil {
		p.status.SetText("导出失败：" + err.Error())
		return
	}
	p.status.SetText("已导出 Markdown / JSON：" + out)
}

func (u *ui) sendNotesBook(p *notesPanel) {
	if p.book == nil || p.busy {
		return
	}
	anns := u.selectedNotes(p)
	if len(anns) == 0 {
		anns = p.anns
	}
	if len(anns) == 0 && len(p.public) == 0 {
		p.status.SetText("没有可生成的笔记；先拉取微信读书笔记或书友公开内容")
		return
	}
	p.busy = true
	u.setNotesBusy(p, true)
	p.status.SetText("正在生成《读书笔记》并转换 AZW3…")
	book := p.book
	gen := p.gen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		out, err := u.svc.BuildNotesBook(ctx, book, anns)
		fyne.Do(func() {
			if p.gen.Load() != gen {
				return
			}
			p.busy = false
			u.setNotesBusy(p, false)
			if err != nil {
				p.status.SetText("生成笔记书失败：" + err.Error())
				dialog.ShowError(err, u.win)
				return
			}
			extra := ""
			if len(p.public) > 0 {
				extra = fmt.Sprintf("\n含 %d 条书友公开内容（只读附录）", len(p.public))
			}
			p.status.SetText("已生成笔记书：" + out)
			dialog.ShowInformation("笔记书已生成", "《"+book.Title+"》读书笔记\n"+out+extra, u.win)
		})
	}()
}

func (u *ui) selectedNotes(p *notesPanel) []model.Annotation {
	out := make([]model.Annotation, 0, len(p.anns))
	for _, a := range p.anns {
		if a.Uploadable() && p.selected[a.Key] {
			out = append(out, a)
		}
	}
	return out
}

func (u *ui) setNotesBusy(p *notesPanel, busy bool) {
	if p.pullBtn != nil {
		if busy {
			p.pullBtn.Disable()
		} else {
			p.pullBtn.Enable()
		}
	}
	if p.bookBtn != nil {
		if busy {
			p.bookBtn.Disable()
		} else {
			p.bookBtn.Enable()
		}
	}
}

func (u *ui) renderNotes(p *notesPanel) {
	if p == nil {
		return
	}
	p.weTab.Text = fmt.Sprintf("微信读书 %d", len(p.anns))
	p.pubTab.Text = fmt.Sprintf("书友 %d", len(p.public))
	p.kdTab.Text = fmt.Sprintf("Kindle %d", len(p.kindle))
	p.mgTab.Text = fmt.Sprintf("合并 %d", len(p.anns)+len(p.kindle))
	u.renderWeRead(p)
	u.renderPublic(p)
	u.renderKindle(p)
	u.renderMerged(p)
	p.tabs.Refresh()
	u.renderNotesSummary(p)
}

func (u *ui) renderPublic(p *notesPanel) {
	p.pubBox.Objects = p.pubBox.Objects[:0]
	head := container.NewBorder(nil, nil, nil,
		widget.NewButtonWithIcon("拉取书友内容", theme.DownloadIcon(), func() { u.pullPublicNotes(p) }),
		widget.NewLabelWithStyle("只读公开内容 · 不进入上传队列", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))
	p.pubBox.Add(head)
	p.pubBox.Add(widget.NewSeparator())
	if len(p.public) == 0 {
		text := "还没有书友公开内容。\n点“拉取书友内容”获取公开书评、热门划线和公开想法。"
		if p.publicErr != "" {
			text += "\n上次拉取失败：" + p.publicErr
		}
		msg := widget.NewLabel(text)
		msg.Wrapping = fyne.TextWrapWord
		p.pubBox.Add(msg)
		p.pubBox.Refresh()
		return
	}
	for _, group := range []struct{ kind, label string }{
		{"bestbookmark", "热门划线"},
		{"thought", "书友想法"},
		{"review", "书友书评"},
	} {
		var rows []model.Annotation
		for _, a := range p.public {
			kind := a.SourceKind
			if kind == "" {
				switch a.Kind {
				case "highlight":
					kind = "bestbookmark"
				case "review":
					kind = "review"
				default:
					kind = "thought"
				}
			}
			if kind == group.kind {
				rows = append(rows, a)
			}
		}
		if len(rows) == 0 {
			continue
		}
		p.pubBox.Add(widget.NewLabelWithStyle(group.label, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		for _, a := range rows {
			body := container.NewVBox()
			if a.Text != "" || group.kind != "review" {
				text := a.Text
				if text == "" {
					text = "（无划线原文）"
				}
				quote := widget.NewLabel(text)
				quote.Wrapping = fyne.TextWrapWord
				body.Add(quote)
			}
			if a.Note != "" {
				note := widget.NewLabel("内容：" + a.Note)
				note.Wrapping = fyne.TextWrapWord
				body.Add(note)
			}
			meta := a.OwnerLabel()
			var extra []string
			if a.Users > 0 {
				extra = append(extra, fmt.Sprintf("%d 人划线", a.Users))
			}
			if a.Likes > 0 {
				extra = append(extra, fmt.Sprintf("%d 赞", a.Likes))
			}
			if a.ChapterTitle != "" {
				extra = append(extra, a.ChapterTitle)
			}
			if len(extra) > 0 {
				meta += " · " + strings.Join(extra, " · ")
			}
			body.Add(widget.NewLabelWithStyle(meta, fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))
			p.pubBox.Add(container.NewPadded(body))
			p.pubBox.Add(widget.NewSeparator())
		}
	}
	p.pubBox.Refresh()
}

func (u *ui) renderWeRead(p *notesPanel) {
	p.weBox.Objects = p.weBox.Objects[:0]
	if len(p.anns) == 0 {
		p.weBox.Add(widget.NewLabel("还没有拉取微信读书笔记。\n点下方“拉取笔记”获取划线与批注。"))
		p.weBox.Refresh()
		return
	}
	lastChapter := ""
	for i := range p.anns {
		a := p.anns[i]
		chapter := strings.TrimSpace(a.ChapterTitle)
		if chapter == "" {
			chapter = "未分章"
		}
		if chapter != lastChapter {
			lastChapter = chapter
			head := widget.NewLabelWithStyle(chapter, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			p.weBox.Add(head)
		}
		key := a.Key
		check := widget.NewCheck("", func(on bool) {
			if on {
				p.selected[key] = true
			} else {
				delete(p.selected, key)
			}
			u.renderNotesSummary(p)
		})
		check.SetChecked(p.selected[key])
		quote := a.Text
		if quote == "" {
			quote = "（无划线原文）"
		}
		label := widget.NewLabel(quote)
		label.Wrapping = fyne.TextWrapWord
		body := container.NewVBox(label)
		if a.Note != "" {
			note := widget.NewLabel("批注：" + a.Note)
			note.Wrapping = fyne.TextWrapWord
			body.Add(note)
		}
		meta := a.Range
		if meta != "" {
			meta = " · " + meta
		}
		body.Add(widget.NewLabelWithStyle(chapter+meta, fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))
		p.weBox.Add(container.NewBorder(nil, nil, check, nil, body))
		p.weBox.Add(widget.NewSeparator())
	}
	p.weBox.Refresh()
}

func (u *ui) renderKindle(p *notesPanel) {
	p.kdBox.Objects = p.kdBox.Objects[:0]
	if len(p.kindle) == 0 {
		p.kdBox.Add(widget.NewLabel("Kindle 里没有已配对的笔记。\n需先在原生阅读器划线，或连接 Kindle。"))
		p.kdBox.Refresh()
		return
	}
	for _, c := range p.kindle {
		label := widget.NewLabel(c.Text)
		label.Wrapping = fyne.TextWrapWord
		body := container.NewVBox(label)
		if c.Note != "" {
			note := widget.NewLabel("笔记：" + c.Note)
			note.Wrapping = fyne.TextWrapWord
			body.Add(note)
		}
		meta := c.Kind
		if c.Location != nil {
			meta += fmt.Sprintf(" · 位置 %d", *c.Location)
		}
		body.Add(widget.NewLabelWithStyle("我的 · "+meta, fyne.TextAlignLeading, fyne.TextStyle{Italic: true}))
		p.kdBox.Add(body)
		p.kdBox.Add(widget.NewSeparator())
	}
	p.kdBox.Refresh()
}

func (u *ui) renderMerged(p *notesPanel) {
	p.mgBox.Objects = p.mgBox.Objects[:0]
	if len(p.anns) == 0 && len(p.kindle) == 0 {
		p.mgBox.Add(widget.NewLabel("两边都还没有笔记。"))
		p.mgBox.Refresh()
		return
	}
	p.mgBox.Add(widget.NewLabelWithStyle(fmt.Sprintf("我的微信读书 %d 条 · Kindle %d 条 · 书友公开 %d 条", len(p.anns), len(p.kindle), len(p.public)), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
	p.mgBox.Add(widget.NewLabel("合并视图只对照我的笔记；书友内容在“书友”页签，只读且不会上传。"))
	seen := map[string]bool{}
	for _, a := range p.anns {
		text := a.Text
		if a.Note != "" {
			text += "  ｜批注：" + a.Note
		}
		seen[strings.TrimSpace(a.Text)] = true
		label := widget.NewLabel("微信读书 · 我的  " + text)
		label.Wrapping = fyne.TextWrapWord
		p.mgBox.Add(label)
	}
	for _, c := range p.kindle {
		if seen[strings.TrimSpace(c.Text)] {
			continue
		}
		text := c.Text
		if c.Note != "" {
			text += "  ｜笔记：" + c.Note
		}
		label := widget.NewLabel("Kindle · 我的  " + text)
		label.Wrapping = fyne.TextWrapWord
		p.mgBox.Add(label)
	}
	p.mgBox.Refresh()
}

func (u *ui) renderNotesSummary(p *notesPanel) {
	if p.summary == nil {
		return
	}
	n := len(u.selectedNotes(p))
	p.summary.SetText(fmt.Sprintf("已选 %d 条我的笔记 · 我的 %d 条 · 书友 %d 条 · Kindle %d 条", n, len(p.anns), len(p.public), len(p.kindle)))
	if p.uploadBtn != nil {
		if p.book != nil && len(p.book.NewNotes) > 0 {
			p.uploadBtn.Enable()
		} else {
			p.uploadBtn.Disable()
		}
	}
}

func (u *ui) applyNotesTheme() {
	if u.notes == nil {
		return
	}
	u.notes.bg.FillColor = theme.Color(theme.ColorNameBackground)
	u.notes.bg.Refresh()
	u.notes.scrim.FillColor = color.NRGBA{R: 2, G: 6, B: 23, A: 150}
	u.notes.scrim.Refresh()
}

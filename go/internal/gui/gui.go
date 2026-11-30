// Package gui is the Fyne desktop front end. It mirrors the Python tkinter
// layout: a cover grid, a detail pane, QR login, USB polling, a serial job
// queue, and download/cancel toggles.
package gui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	_ "golang.org/x/image/webp"

	"github.com/robinhoo1973/InkBridge/go/internal/deps"
	"github.com/robinhoo1973/InkBridge/go/internal/kindle"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// Run starts the desktop application and blocks until the window closes.
func Run(opts service.Options) int {
	setupWindowsAppID()
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		fmt.Fprintln(os.Stderr, "GUI 需要图形显示环境（DISPLAY 或 WAYLAND_DISPLAY）")
		return 2
	}
	svc, err := service.Open(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer svc.Close()

	a := fyneapp.NewWithID("Kindle.WeRead.Sync.1")
	dark := a.Preferences().BoolWithFallback("dark", a.Settings().ThemeVariant() == theme.VariantDark)
	variant := theme.VariantLight
	if dark {
		variant = theme.VariantDark
	}
	a.Settings().SetTheme(newInkTheme(variant))
	icon := appIcon()
	if icon != nil {
		a.SetIcon(icon)
	}
	win := a.NewWindow("Kindle × 微信读书 同步工具  v" + version.String())
	if icon != nil {
		win.SetIcon(icon)
	}
	ui := newUI(a, win, svc)
	ui.dark = dark
	win.SetContent(ui.root)
	win.Canvas().SetOnTypedKey(ui.handleKey)
	win.Resize(fyne.NewSize(1100, 620))
	win.SetCloseIntercept(func() {
		ui.shutdown()
		win.Close()
	})
	ui.start()
	a.Lifecycle().SetOnStarted(func() {
		if !ui.svc.HasSession() && os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") != "1" {
			ui.showLogin()
		}
	})
	win.ShowAndRun()
	return 0
}

type job struct {
	book   *model.Book
	target string
	ctx    context.Context
	cancel context.CancelFunc
}

type ui struct {
	app fyne.App
	win fyne.Window
	svc *service.App

	root        fyne.CanvasObject
	grid        *fyne.Container
	catalogView fyne.CanvasObject
	empty       fyne.CanvasObject
	emptyLabel  *widget.Label
	cards       map[string]*bookCard
	catalog     []*model.Book
	selected    *model.Book

	loginBtn    *widget.Button
	settingsBtn *widget.Button
	depWarning  string
	kindleChip  *canvas.Text
	search      *widget.Entry
	status      *widget.Label
	progress    *widget.ProgressBar

	detailCover  *canvas.Image
	detailTitle  *widget.Label
	detailAuthor *widget.Label
	detailState  *widget.Label
	detailNotes  *widget.Label
	koBtn        *widget.Button
	kindleBtn    *widget.Button
	notesBtn     *widget.Button

	coverSem   chan struct{}
	coverMu    sync.Mutex
	coverCache map[string]image.Image

	jobsMu sync.Mutex
	queued []*job
	active *job
	worker bool
	closed bool

	apiHelpShown bool

	loginMu       sync.Mutex
	login         *omni.LoginSession
	loginD        *dialog.CustomDialog
	loginStarting bool
	mounting      bool
	mountWarn     bool

	dark bool
}

func newUI(a fyne.App, win fyne.Window, svc *service.App) *ui {
	u := &ui{
		app: a, win: win, svc: svc,
		cards: map[string]*bookCard{}, coverSem: make(chan struct{}, 4),
		coverCache: map[string]image.Image{}, dark: true,
	}
	u.build()
	return u
}

func (u *ui) build() {
	u.loginBtn = widget.NewButtonWithIcon("未登录", theme.LoginIcon(), u.onLogin)
	u.loginBtn.Importance = widget.HighImportance
	u.kindleChip = canvas.NewText("Kindle 未连接", hex("#f87171"))
	u.kindleChip.TextSize = 13
	u.kindleChip.TextStyle = fyne.TextStyle{Bold: true}
	u.search = widget.NewEntry()
	u.search.SetPlaceHolder("搜索书名 / 作者")
	u.search.OnChanged = func(string) { u.renderCatalog() }
	refresh := widget.NewButtonWithIcon("刷新", theme.ViewRefreshIcon(), func() { u.refreshCatalog(true) })
	syncAll := widget.NewButtonWithIcon("同步全部笔记", theme.MailSendIcon(), u.syncAll)
	u.settingsBtn = widget.NewButtonWithIcon("", theme.SettingsIcon(), u.showDoctor)
	settings := u.settingsBtn
	themeBtn := widget.NewButtonWithIcon("", theme.ColorChromaticIcon(), u.toggleTheme)
	clearSearch := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { u.search.SetText("") })
	left := container.NewHBox(syncAll, refresh, widget.NewLabel("搜索:"),
		container.NewGridWrap(fyne.NewSize(230, 36), u.search), clearSearch)
	right := container.NewHBox(container.NewCenter(u.kindleChip), u.loginBtn, settings, themeBtn)
	top := container.NewBorder(nil, nil, left, right)

	u.grid = container.NewGridWrap(fyne.NewSize(180, 360))
	u.emptyLabel = widget.NewLabel("还没有书；请连接 Kindle 或登录微信读书")
	u.empty = container.NewCenter(u.emptyLabel)
	u.empty.Hide()
	u.catalogView = container.NewStack(container.NewVScroll(u.grid), u.empty)

	u.detailCover = canvas.NewImageFromResource(theme.DocumentIcon())
	u.detailCover.FillMode = canvas.ImageFillContain
	u.detailCover.SetMinSize(fyne.NewSize(200, 240))
	u.detailTitle = widget.NewLabelWithStyle("请选择一本书", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	u.detailTitle.Wrapping = fyne.TextWrapWord
	u.detailAuthor = widget.NewLabel("")
	u.detailAuthor.Alignment = fyne.TextAlignCenter
	u.detailAuthor.Wrapping = fyne.TextWrapWord
	u.detailState = widget.NewLabel("")
	u.detailState.Alignment = fyne.TextAlignCenter
	u.detailState.Wrapping = fyne.TextWrapWord
	u.detailNotes = widget.NewLabel("")
	u.detailNotes.Alignment = fyne.TextAlignCenter
	u.detailNotes.Wrapping = fyne.TextWrapWord
	u.koBtn = widget.NewButtonWithIcon("下载到 KOReader", theme.DownloadIcon(), func() { u.toggleKO(u.selected) })
	u.kindleBtn = widget.NewButtonWithIcon("推送到 Kindle", theme.UploadIcon(), func() { u.toggleKindle(u.selected) })
	u.notesBtn = widget.NewButtonWithIcon("同步笔记", theme.MailSendIcon(), func() { u.toggleNotes(u.selected) })
	u.koBtn.Disable()
	u.kindleBtn.Disable()
	u.notesBtn.Disable()
	detail := container.NewVBox(
		u.detailCover,
		u.detailTitle,
		u.detailAuthor,
		widget.NewSeparator(),
		u.detailState,
		u.detailNotes,
		widget.NewSeparator(),
		u.koBtn,
		u.kindleBtn,
		u.notesBtn,
	)
	split := container.NewHSplit(u.catalogView, container.NewVScroll(detail))
	split.SetOffset(0.72)

	u.status = widget.NewLabel("正在检查 Kindle…")
	u.progress = widget.NewProgressBar()
	u.progress.Hide()
	hint := canvas.NewText("W 下载 · K 推送 · S 笔记 · R 刷新", theme.Color(theme.ColorNameDisabled))
	hint.TextSize = 12
	bottom := container.NewBorder(nil, nil, u.status, hint)
	bottom = container.NewVBox(u.progress, bottom)

	u.updateDeviceChip()
	u.root = container.NewBorder(top, bottom, nil, nil, split)
}

func (u *ui) toggleTheme() {
	u.dark = !u.dark
	variant := theme.VariantLight
	if u.dark {
		variant = theme.VariantDark
	}
	u.app.Settings().SetTheme(newInkTheme(variant))
	u.app.Preferences().SetBool("dark", u.dark)
	for _, card := range u.cards {
		card.applyTheme()
	}
}

func (u *ui) updateDeviceChip() {
	if u.kindleChip == nil {
		return
	}
	if u.svc.RootPath() == "" {
		u.kindleChip.Text = "Kindle 未连接"
		u.kindleChip.Color = hex("#f87171")
	} else {
		u.kindleChip.Text = "Kindle 已连接"
		u.kindleChip.Color = hex("#4ade80")
	}
	u.kindleChip.Refresh()
}

func (u *ui) start() {
	u.updateLoginChip()
	u.updateDeviceChip()
	u.refreshCatalog(u.svc.HasSession())
	go u.pollUSB()
	go u.checkDeps()
}

func (u *ui) shutdown() {
	u.jobsMu.Lock()
	u.closed = true
	active := u.active
	u.jobsMu.Unlock()
	if active != nil {
		active.cancel()
	}
	u.loginMu.Lock()
	if u.login != nil {
		u.login.Stop()
		u.login = nil
	}
	u.loginMu.Unlock()
}

func (u *ui) handleKey(ev *fyne.KeyEvent) {
	if entry, ok := u.win.Canvas().Focused().(*widget.Entry); ok && entry != nil {
		return
	}
	switch ev.Name {
	case fyne.KeyR:
		u.refreshCatalog(true)
	case fyne.KeyL:
		u.onLogin()
	case fyne.KeyW:
		u.toggleKO(u.selected)
	case fyne.KeyK:
		u.toggleKindle(u.selected)
	case fyne.KeyS:
		u.toggleNotes(u.selected)
	}
}

func (u *ui) updateLoginChip() {
	text := "未登录"
	icon := theme.LoginIcon()
	if u.svc.HasSession() {
		text = "已登录"
		icon = theme.AccountIcon()
	}
	fyne.Do(func() {
		u.loginBtn.SetText(text)
		u.loginBtn.SetIcon(icon)
	})
}

func (u *ui) setStatus(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fyne.Do(func() { u.status.SetText(msg) })
}

func (u *ui) indeterminate(label string) {
	fyne.Do(func() {
		u.progress.Show()
		u.progress.SetValue(0.55)
		if label != "" {
			u.status.SetText(label)
		}
	})
}

func (u *ui) setProgress(done, total int, label string) {
	fyne.Do(func() {
		if total <= 0 {
			u.progress.Hide()
			return
		}
		u.progress.Show()
		u.progress.SetValue(float64(done) / float64(total))
		if label != "" {
			u.status.SetText(fmt.Sprintf("%s  %d/%d", label, done, total))
		}
	})
}

func (u *ui) refreshCatalog(withRemote bool) {
	u.jobsMu.Lock()
	busy := u.active != nil || len(u.queued) > 0
	u.jobsMu.Unlock()
	if busy {
		u.setStatus("任务进行中，完成后自动刷新")
		return
	}
	u.setStatus("正在读取书架…")
	go func() {
		books, err := u.svc.Catalog(withRemote)
		fyne.Do(func() {
			u.applyCatalog(books)
			u.progress.Hide()
			if err != nil {
				if weread.APIDisabled(err.Error()) {
					u.setStatus("微信读书 API 未开启；请在设置中查看开通步骤")
					if !u.apiHelpShown {
						u.apiHelpShown = true
						dialog.ShowInformation("微信读书 API 未开启", weread.APIHelp, u.win)
					}
				} else {
					u.setStatus("读取书架失败: %s", err)
				}
				return
			}
			u.setStatus("%s", u.catalogStatus())
		})
	}()
}

func (u *ui) applyCatalog(books []*model.Book) {
	u.catalog = books
	u.renderCatalog()
}

// renderCatalog filters the full catalog by the search entry and rebuilds the
// cover grid. The selected book is preserved by ID.
func (u *ui) renderCatalog() {
	selectedID := ""
	if u.selected != nil {
		selectedID = u.selected.BookID
	}
	query := strings.ToLower(strings.TrimSpace(u.search.Text))
	filtered := make([]*model.Book, 0, len(u.catalog))
	for _, b := range u.catalog {
		if query == "" || strings.Contains(strings.ToLower(b.Title), query) ||
			strings.Contains(strings.ToLower(b.Author), query) {
			filtered = append(filtered, b)
		}
	}
	u.cards = make(map[string]*bookCard, len(filtered))
	u.grid.Objects = u.grid.Objects[:0]
	for _, b := range filtered {
		card := newBookCard(u, b)
		u.cards[b.BookID] = card
		u.grid.Add(card)
		u.loadCover(b, func(img image.Image) {
			card.cover.Image = img
			card.cover.Refresh()
		})
	}
	u.grid.Refresh()
	if len(filtered) == 0 {
		if len(u.catalog) == 0 {
			u.emptyLabel.SetText("还没有书；请连接 Kindle 或登录微信读书")
		} else {
			u.emptyLabel.SetText("没有匹配的书")
		}
		u.empty.Show()
	} else {
		u.empty.Hide()
	}
	if u.status != nil {
		u.status.SetText(u.catalogStatus())
	}
	var keep *model.Book
	for _, b := range filtered {
		if b.BookID == selectedID {
			keep = b
			break
		}
	}
	if keep != nil {
		u.selectBook(keep)
	} else {
		u.selected = nil
		u.showEmptyDetail()
	}
}

func (u *ui) checkDeps() {
	var missing []string
	for _, status := range deps.Statuses(u.svc.Paths) {
		if !status.OK {
			missing = append(missing, status.Label)
		}
	}
	if len(missing) == 0 {
		return
	}
	fyne.Do(func() {
		u.depWarning = "缺少组件: " + strings.Join(missing, "、") + "；点设置安装"
		u.settingsBtn.SetIcon(theme.WarningIcon())
		u.status.SetText(u.catalogStatus())
	})
}

func (u *ui) catalogStatus() string {
	if u.depWarning != "" {
		return u.depWarning
	}
	total := len(u.catalog)
	query := strings.TrimSpace(u.search.Text)
	if query == "" {
		return fmt.Sprintf("共 %d 本；本地缓存与微信读书书架", total)
	}
	shown := 0
	for _, b := range u.catalog {
		if strings.Contains(strings.ToLower(b.Title), strings.ToLower(query)) ||
			strings.Contains(strings.ToLower(b.Author), strings.ToLower(query)) {
			shown++
		}
	}
	return fmt.Sprintf("筛选 %d / 共 %d 本", shown, total)
}

func (u *ui) showEmptyDetail() {
	u.detailTitle.SetText("请选择一本书")
	u.detailAuthor.SetText("")
	u.detailState.SetText("")
	u.detailNotes.SetText("")
	u.detailCover.Image = nil
	u.detailCover.Resource = theme.DocumentIcon()
	u.detailCover.Refresh()
	u.koBtn.Disable()
	u.kindleBtn.Disable()
	u.notesBtn.Disable()
}

func (u *ui) selectBook(b *model.Book) {
	u.selected = b
	u.detailCover.Image = nil
	u.detailCover.Resource = theme.DocumentIcon()
	u.detailCover.Refresh()
	for id, card := range u.cards {
		card.setSelected(id == b.BookID)
	}
	u.detailTitle.SetText(b.Title)
	u.detailAuthor.SetText(b.Author)
	u.detailState.SetText(bookState(b))
	notes := "笔记："
	if b.NotesCount == 0 {
		notes += "无"
	} else {
		notes += fmt.Sprintf("%d 条，新增 %d 条", b.NotesCount, len(b.NewNotes))
	}
	u.detailNotes.SetText(notes)
	root := u.svc.RootPath()
	if u.isPending(b.BookID, "koreader") {
		u.koBtn.SetText("取消 KOReader 下载")
		u.koBtn.Enable()
	} else if b.OnKOReader && root != "" {
		u.koBtn.SetText("删除 KOReader 副本")
		u.koBtn.Enable()
	} else if root == "" && b.EPUBPath != "" {
		u.koBtn.SetText("EPUB 已在本地（等待 Kindle）")
		u.koBtn.Disable()
	} else if root == "" {
		u.koBtn.SetText("下载 EPUB 到本地")
		u.koBtn.Enable()
	} else {
		u.koBtn.SetText("下载到 KOReader")
		u.koBtn.Enable()
	}
	if u.isPending(b.BookID, "kindle") {
		u.kindleBtn.SetText("取消 Kindle 任务")
		u.kindleBtn.Enable()
	} else if b.Shelf != "" && !b.Stale && root != "" {
		u.kindleBtn.SetText("删除 Kindle 文件")
		u.kindleBtn.Enable()
	} else if root == "" {
		u.kindleBtn.SetText("下载并转换为 AZW3")
		u.kindleBtn.Enable()
	} else {
		u.kindleBtn.SetText("推送到 Kindle")
		u.kindleBtn.Enable()
	}
	if u.isPending(b.BookID, "notes") {
		u.notesBtn.SetText("取消笔记同步")
		u.notesBtn.Enable()
	} else if b.Shelf == "" || len(b.NewNotes) == 0 {
		u.notesBtn.SetText("同步笔记")
		u.notesBtn.Disable()
	} else {
		u.notesBtn.SetText("同步笔记")
		u.notesBtn.Enable()
	}
	u.loadCover(b, func(img image.Image) {
		if u.selected != nil && u.selected.BookID == b.BookID {
			u.detailCover.Image = img
			u.detailCover.Refresh()
		}
	})
}

func (u *ui) loadCover(b *model.Book, apply func(image.Image)) {
	if b.CoverURL == "" {
		return
	}
	u.coverMu.Lock()
	img := u.coverCache[b.BookID]
	u.coverMu.Unlock()
	if img != nil {
		apply(img)
		return
	}
	go func() {
		u.coverSem <- struct{}{}
		defer func() { <-u.coverSem }()
		data, err := u.svc.Cover(context.Background(), b)
		if err != nil {
			return
		}
		decoded, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		u.coverMu.Lock()
		u.coverCache[b.BookID] = decoded
		u.coverMu.Unlock()
		fyne.Do(func() { apply(decoded) })
	}()
}

func bookState(b *model.Book) string {
	ko, kindle := "·", "·"
	if b.OnKOReader {
		ko = "✓"
	}
	if b.Shelf != "" {
		kindle = "✓"
	}
	return fmt.Sprintf("KOReader %s    Kindle %s    %s", ko, kindle, b.Status)
}

// ---------------------------------------------------------------- job queue

func (u *ui) isPending(id, target string) bool {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book.BookID == id && u.active.target == target {
		return true
	}
	for _, j := range u.queued {
		if j.book.BookID == id && j.target == target {
			return true
		}
	}
	return false
}

func (u *ui) enqueue(b *model.Book, target, verb string) {
	ctx, cancel := context.WithCancel(context.Background())
	copied := *b
	j := &job{book: &copied, target: target, ctx: ctx, cancel: cancel}
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		cancel()
		return
	}
	u.queued = append(u.queued, j)
	start := !u.worker
	if start {
		u.worker = true
	}
	remaining := len(u.queued)
	u.jobsMu.Unlock()
	u.setStatus("%s：%s（队列 %d）", verb, b.Title, remaining)
	u.selectBook(b)
	if start {
		go u.workerLoop()
	}
}

func (u *ui) workerLoop() {
	for {
		u.jobsMu.Lock()
		if len(u.queued) == 0 {
			u.worker = false
			u.jobsMu.Unlock()
			return
		}
		j := u.queued[0]
		u.queued = u.queued[1:]
		u.active = j
		u.jobsMu.Unlock()

		u.runJob(j)

		u.jobsMu.Lock()
		u.active = nil
		closed := u.closed
		u.jobsMu.Unlock()
		j.cancel()
		if closed {
			return
		}
		u.refreshCatalog(false)
	}
}

func (u *ui) runJob(j *job) {
	b := j.book
	switch j.target {
	case "koreader":
		u.setStatus("正在下载到 KOReader：%s", b.Title)
		if _, err := u.svc.Download(j.ctx, b, u.setProgress); err != nil {
			u.jobError("下载到 KOReader 失败", err)
			return
		}
		u.setStatus("已下载到 KOReader：%s", b.Title)
	case "kindle":
		if u.svc.RootPath() == "" {
			u.indeterminate("Kindle 未连接，正在下载并转换为 AZW3…")
			u.setStatus("Kindle 未连接，正在下载并转换为 AZW3：%s", b.Title)
			if err := u.svc.PrepareKindle(j.ctx, b); err != nil {
				u.jobError("下载/转换失败", err)
				return
			}
			u.setStatus("AZW3 已生成并暂存；连接 Kindle 后可推送：%s", b.Title)
			return
		}
		u.indeterminate("正在转换并推送到 Kindle…")
		u.setStatus("正在转换并推送到 Kindle：%s", b.Title)
		if b.EPUBPath == "" {
			if _, err := u.svc.Download(j.ctx, b, u.setProgress); err != nil {
				u.jobError("下载失败", err)
				return
			}
		}
		if err := u.svc.Convert(j.ctx, b, u.setProgress); err != nil {
			u.jobError("转换失败", err)
			return
		}
		u.setStatus("已推送到 Kindle：%s", b.Title)
	case "delete-koreader":
		u.indeterminate("正在删除 KOReader 缓存…")
		u.setStatus("正在删除 KOReader 缓存：%s", b.Title)
		if err := u.svc.DeleteKOReader(b); err != nil {
			u.jobError("删除失败", err)
			return
		}
		u.setStatus("已删除 KOReader 缓存：%s", b.Title)
	case "delete-kindle":
		u.indeterminate("正在删除 Kindle 文件…")
		u.setStatus("正在删除 Kindle 文件：%s", b.Title)
		if err := u.svc.DeleteKindle(b); err != nil {
			u.jobError("删除失败", err)
			return
		}
		u.setStatus("已删除 Kindle 文件：%s", b.Title)
	case "notes":
		u.syncNotes(j)
	}
}

func (u *ui) syncNotes(j *job) {
	b := j.book
	if len(b.NewNotes) == 0 {
		u.setStatus("没有新笔记：%s", b.Title)
		return
	}
	u.indeterminate("正在导出笔记…")
	u.setStatus("正在导出笔记：%s", b.Title)
	out, records, err := u.svc.Notes(b)
	if err != nil {
		u.jobError("写入笔记失败", err)
		return
	}
	if !omni.LoggedIn(u.svc.Paths.StateDir) {
		u.setStatus("已导出 %d 条笔记到 %s（微信读书未登录，未上传）", len(records), out)
		return
	}
	u.indeterminate("正在上传笔记…")
	u.setStatus("正在上传 %d 条笔记：%s", len(records), b.Title)
	ok, skipped, failed, err := u.svc.Upload(b, records)
	if err != nil {
		u.jobError("上传笔记失败", err)
		return
	}
	u.setStatus("笔记同步完成：成功 %d，跳过 %d，失败 %d", ok, skipped, failed)
}

func (u *ui) jobError(prefix string, err error) {
	if err == context.Canceled {
		u.setStatus("已取消")
		return
	}
	msg := prefix + "：" + err.Error()
	u.setStatus("%s", msg)
	fyne.Do(func() { dialog.ShowError(fmt.Errorf("%s", msg), u.win) })
}

func (u *ui) toggleJob(b *model.Book, target string) bool {
	u.jobsMu.Lock()
	for i, j := range u.queued {
		if j.book.BookID == b.BookID && j.target == target {
			u.queued = append(u.queued[:i], u.queued[i+1:]...)
			remaining := len(u.queued)
			u.jobsMu.Unlock()
			u.setStatus("已从下载列表移除：%s（队列剩 %d 项）", b.Title, remaining)
			u.selectBook(b)
			return true
		}
	}
	active := u.active
	u.jobsMu.Unlock()
	if active != nil && active.book.BookID == b.BookID && active.target == target {
		dialog.ShowConfirm("取消任务", fmt.Sprintf("《%s》正在处理，确定取消？", b.Title), func(ok bool) {
			if ok {
				active.cancel()
				u.setStatus("正在取消：%s…", b.Title)
			}
		}, u.win)
		return true
	}
	return false
}

func (u *ui) toggleKO(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if u.toggleJob(b, "koreader") {
		return
	}
	if u.svc.RootPath() == "" && b.EPUBPath != "" {
		dialog.ShowInformation("EPUB 已在本地", "连接 Kindle 后再点击 KoReader 图标推送。", u.win)
		return
	}
	if b.OnKOReader && b.EPUBPath != "" && u.svc.RootPath() != "" {
		dialog.ShowConfirm("删除 KOReader 缓存", fmt.Sprintf("删除《%s》的 KOReader EPUB？", b.Title), func(ok bool) {
			if ok {
				u.enqueue(b, "delete-koreader", "正在删除")
			}
		}, u.win)
		return
	}
	u.enqueue(b, "koreader", "正在加入下载列表")
}

func (u *ui) toggleKindle(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if u.toggleJob(b, "kindle") {
		return
	}
	if b.Shelf != "" && !b.Stale {
		dialog.ShowConfirm("删除 Kindle 文件", fmt.Sprintf("删除《%s》的 Kindle AZW3 及 .sdr 阅读数据？", b.Title), func(ok bool) {
			if ok {
				u.enqueue(b, "delete-kindle", "正在删除")
			}
		}, u.win)
		return
	}
	u.enqueue(b, "kindle", "正在加入下载列表")
}

func (u *ui) toggleNotes(b *model.Book) {
	if b == nil {
		return
	}
	if b.Shelf == "" {
		dialog.ShowInformation("没有 Kindle 文件", "Kindle 原生书架没有该书；先推送到 Kindle。", u.win)
		return
	}
	if b.EPUBPath == "" {
		dialog.ShowError(fmt.Errorf("缺少 EPUB，无法定位笔记章节；请先下载"), u.win)
		return
	}
	if len(b.NewNotes) == 0 {
		dialog.ShowInformation("没有新笔记", "这本书的笔记都已同步，或还没有在 Kindle 上划线。", u.win)
		return
	}
	verb := "导出"
	if u.svc.HasSession() {
		verb = "上传"
	}
	dialog.ShowConfirm("同步笔记", fmt.Sprintf("%s %d 条新笔记？", verb, len(b.NewNotes)), func(ok bool) {
		if ok {
			u.enqueue(b, "notes", "正在同步笔记")
		}
	}, u.win)
}

func (u *ui) syncAll() {
	if u.svc.RootPath() == "" {
		dialog.ShowInformation("Kindle 未连接", "请先连接 Kindle USB。", u.win)
		return
	}
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "请先扫码登录，再同步笔记。", u.win)
		u.showLogin()
		return
	}
	candidates := make([]*model.Book, 0)
	total := 0
	for _, b := range u.catalog {
		if b.Shelf != "" && len(b.NewNotes) > 0 {
			candidates = append(candidates, b)
			total += len(b.NewNotes)
		}
	}
	if len(candidates) == 0 {
		dialog.ShowInformation("没有待同步笔记", "所有 Kindle 笔记都已同步，或还没有划线。", u.win)
		return
	}
	dialog.ShowConfirm("同步所有笔记", fmt.Sprintf("共 %d 本书、%d 条新笔记。\n上传到微信读书？", len(candidates), total), func(ok bool) {
		if !ok {
			return
		}
		for _, b := range candidates {
			u.enqueue(b, "notes", "正在同步笔记")
		}
	}, u.win)
}

// ------------------------------------------------------------------- login

func (u *ui) onLogin() {
	if u.svc.HasSession() {
		dialog.ShowConfirm("重新登录", "当前已登录。重新扫码登录？", func(ok bool) {
			if ok {
				u.showLogin()
			}
		}, u.win)
		return
	}
	u.showLogin()
}

func (u *ui) showLogin() {
	u.loginMu.Lock()
	if u.login != nil || u.loginStarting {
		u.loginMu.Unlock()
		return
	}
	u.loginMu.Unlock()

	qr := canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 320, 320)))
	qr.FillMode = canvas.ImageFillContain
	qr.SetMinSize(fyne.NewSize(320, 320))
	status := widget.NewLabel("正在获取微信读书登录二维码…")
	status.Wrapping = fyne.TextWrapWord
	retry := widget.NewButton("重新扫码", nil)
	retry.Hide()
	help := widget.NewLabel("")
	retry.OnTapped = func() { u.beginLogin(qr, status, retry, help) }
	help.Wrapping = fyne.TextWrapWord
	content := container.NewVBox(status, container.NewCenter(qr), retry, help)
	d := dialog.NewCustom("微信读书扫码登录", "关闭", content, u.win)
	d.SetOnClosed(func() {
		u.loginMu.Lock()
		if u.login != nil {
			u.login.Stop()
			u.login = nil
		}
		u.loginD = nil
		u.loginStarting = false
		u.loginMu.Unlock()
	})
	u.loginMu.Lock()
	u.loginD = d
	u.loginMu.Unlock()
	d.Show()
	u.beginLogin(qr, status, retry, help)
}

func (u *ui) beginLogin(qr *canvas.Image, status *widget.Label, retry *widget.Button, help *widget.Label) {
	u.loginMu.Lock()
	if u.login != nil || u.loginStarting {
		u.loginMu.Unlock()
		return
	}
	u.loginStarting = true
	u.loginMu.Unlock()
	if retry != nil {
		retry.Hide()
	}
	if help != nil {
		help.SetText("")
	}
	status.SetText("正在获取微信读书登录二维码…")
	go func() {
		login, err := u.svc.StartLogin()
		fyne.Do(func() {
			u.loginMu.Lock()
			u.loginStarting = false
			closed := u.loginD == nil
			if !closed && err == nil {
				u.login = login
			}
			u.loginMu.Unlock()
			if closed {
				if login != nil {
					login.Stop()
				}
				return
			}
			if err != nil {
				status.SetText("登录启动失败：" + err.Error())
				if retry != nil {
					retry.Show()
				}
				return
			}
			go u.pollLogin(login, qr, status, retry, help)
		})
	}()
}

func (u *ui) pollLogin(login *omni.LoginSession, qr *canvas.Image, status *widget.Label, retry *widget.Button, help *widget.Label) {
	ticker := time.NewTicker(300 * time.Millisecond)
	timeout := time.NewTimer(180 * time.Second)
	defer ticker.Stop()
	defer timeout.Stop()
	last := -1
	for {
		select {
		case <-timeout.C:
			login.Stop()
			u.loginMu.Lock()
			if u.login == login {
				u.login = nil
			}
			u.loginMu.Unlock()
			u.loginFailed("登录超时（180 秒）。请重试。", status, retry, help)
			return
		case <-ticker.C:
			lines := login.QR()
			if len(lines) != last && len(lines) > 0 {
				last = len(lines)
				img := qrImage(lines)
				if img != nil {
					fyne.Do(func() {
						qr.Image = img
						qr.Refresh()
						status.SetText("微信扫码登录，成功后自动继续")
					})
				}
			}
			select {
			case <-login.Done():
				err := login.Err()
				u.loginMu.Lock()
				still := u.login == login
				if still {
					u.login = nil
				}
				u.loginMu.Unlock()
				if !still {
					return
				}
				if err == nil {
					fyne.Do(func() {
						u.loginMu.Lock()
						if u.loginD != nil {
							u.loginD.Hide()
							u.loginD = nil
						}
						u.loginMu.Unlock()
						u.svc.ReloadSession()
						u.updateLoginChip()
						u.setStatus("登录成功，正在刷新书架…")
						u.refreshCatalog(true)
					})
					return
				}
				detail := login.ErrorText()
				u.loginFailed(detail, status, retry, help)
				return
			default:
			}
		}
	}
}

func (u *ui) loginFailed(detail string, status *widget.Label, retry *widget.Button, help *widget.Label) {
	api := weread.APIDisabled(detail)
	fyne.Do(func() {
		if api {
			status.SetText("微信读书 API 未开启；请按提示开通后重试")
			help.SetText("开通步骤已弹出；完成后点击「重新扫码」。")
			dialog.ShowInformation("微信读书 API 未开启", weread.APIHelp, u.win)
		} else {
			msg := strings.TrimSpace(detail)
			if msg == "" {
				msg = "weread-omni 返回非零退出码"
			}
			status.SetText("登录失败；可重试\n" + msg)
			help.SetText(msg)
		}
		if retry != nil {
			retry.Show()
		}
	})
}

// qrImage converts the half-block QR lines to a bitmap.
func qrImage(lines []string) image.Image {
	matrix := make([][]bool, 0, len(lines)*2)
	width := 0
	for _, line := range lines {
		runes := []rune(line)
		if len(runes) > width {
			width = len(runes)
		}
	}
	if width == 0 {
		return nil
	}
	for _, line := range lines {
		top := make([]bool, width)
		bottom := make([]bool, width)
		for i, r := range []rune(line) {
			switch r {
			case '█':
				top[i], bottom[i] = true, true
			case '▀':
				top[i] = true
			case '▄':
				bottom[i] = true
			}
		}
		matrix = append(matrix, top, bottom)
	}
	const module, quiet = 4, 4
	size := (width + quiet*2) * module
	rows := (len(matrix) + quiet*2) * module
	img := image.NewRGBA(image.Rect(0, 0, size, rows))
	for y := 0; y < rows; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, image.White)
		}
	}
	black := image.Black
	for r, row := range matrix {
		for c, on := range row {
			if !on {
				continue
			}
			x0 := (c + quiet) * module
			y0 := (r + quiet) * module
			for y := y0; y < y0+module; y++ {
				for x := x0; x < x0+module; x++ {
					img.Set(x, y, black)
				}
			}
		}
	}
	return img
}

// -------------------------------------------------------------- USB polling

func (u *ui) pollUSB() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	notified := false
	for range ticker.C {
		u.jobsMu.Lock()
		closed := u.closed
		u.jobsMu.Unlock()
		if closed {
			return
		}
		if root := u.svc.RootPath(); root != "" {
			if _, err := os.Stat(filepath.Join(root, "documents")); err != nil {
				u.svc.SetRoot("")
				notified = false
				u.jobsMu.Lock()
				u.mountWarn = false
				u.jobsMu.Unlock()
				fyne.Do(u.updateDeviceChip)
				u.setStatus("Kindle 已断开，切换到本地缓存")
				u.refreshCatalog(false)
			}
			continue
		}
		part, ok := kindle.FindPartition()
		if !ok {
			continue
		}
		if part.Mount != "" {
			root := strings.TrimRight(part.Mount, `/\`)
			if _, err := os.Stat(filepath.Join(root, "documents")); err != nil {
				continue
			}
			u.svc.AttachKindle(root, false)
			fyne.Do(u.updateDeviceChip)
			u.setStatus("已连接 Kindle：%s", root)
			u.refreshCatalog(true)
			if !notified {
				notified = true
				fyne.Do(func() { dialog.ShowInformation("Kindle 已连接", root, u.win) })
			}
			continue
		}
		u.jobsMu.Lock()
		mounting := u.mounting
		if !mounting {
			u.mounting = true
		}
		u.jobsMu.Unlock()
		if mounting {
			continue
		}
		u.setStatus("检测到 Kindle，正在挂载…")
		go func() {
			root, mounted, err := kindle.EnsureMounted()
			fyne.Do(func() {
				u.jobsMu.Lock()
				u.mounting = false
				warn := !u.mountWarn
				if warn {
					u.mountWarn = true
				}
				u.jobsMu.Unlock()
				if err != nil {
					if warn {
						dialog.ShowError(fmt.Errorf("挂载 Kindle 失败：%w", err), u.win)
					}
					u.setStatus("挂载 Kindle 失败: %s", err)
					return
				}
				u.svc.AttachKindle(root, mounted)
				u.jobsMu.Lock()
				u.mountWarn = false
				u.jobsMu.Unlock()
				u.updateDeviceChip()
				u.setStatus("已连接 Kindle：%s", root)
				u.refreshCatalog(true)
			})
		}()
	}
}

// ------------------------------------------------------------------- doctor

func (u *ui) showDoctor() {
	u.setStatus("正在检查环境…")
	go func() {
		statuses := deps.Statuses(u.svc.Paths)
		fyne.Do(func() {
			box := container.NewVBox()
			for _, s := range statuses {
				mark := "✗"
				if s.OK {
					mark = "✓"
				}
				box.Add(widget.NewLabel(fmt.Sprintf("%s %s — %s", mark, s.Label, s.Detail)))
			}
			box.Add(widget.NewButton("自动安装缺失组件", func() {
				go func() {
					err := deps.Install(u.svc.Paths)
					fyne.Do(func() {
						if err != nil {
							dialog.ShowError(err, u.win)
							return
						}
						u.depWarning = ""
						u.settingsBtn.SetIcon(theme.SettingsIcon())
						u.status.SetText(u.catalogStatus())
						dialog.ShowInformation("安装完成", "依赖已检查/安装。", u.win)
					})
				}()
			}))
			box.Add(widget.NewButton("重新扫码登录 weread-omni", u.showLogin))
			dialog.ShowCustom("环境检查", "关闭", box, u.win)
			u.setStatus("%s", u.catalogStatus())
		})
	}()
}

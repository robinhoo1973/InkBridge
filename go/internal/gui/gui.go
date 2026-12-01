// Package gui is the Fyne desktop front end. It mirrors the Python tkinter
// layout: a cover grid, a detail pane, QR login, USB polling, a serial job
// queue, and download/cancel toggles.
package gui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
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
	if dir, err := os.UserCacheDir(); err == nil {
		_ = os.MkdirAll(dir, 0o755)
	}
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

	prepareLinuxTitlebar()
	a := fyneapp.NewWithID("Kindle.WeRead.Sync.1")
	dark := a.Preferences().BoolWithFallback("dark", a.Settings().ThemeVariant() == theme.VariantDark)
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INKBRIDGE_THEME"))) {
	case "dark":
		dark = true
	case "light":
		dark = false
	}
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
	ui.applyTheme()
	win.SetContent(ui.root)
	win.Resize(fyne.NewSize(1180, 760))
	win.SetCloseIntercept(func() {
		ui.shutdown()
		win.Close()
	})
	ui.start()
	a.Lifecycle().SetOnStarted(func() {
		// The hidden infinite progress bar starts animating as soon as the
		// stack layout creates its renderer; stop it until a job needs it.
		ui.progressInf.Stop()
		applyWindowsTitleBar(win.Title(), ui.dark)
		ui.tryCustomTitlebar()
		if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") != "1" {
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

	loginChip     *chip
	kindleChip    *chip
	customLogin   *chip
	customKindle  *chip
	legacyTop     fyne.CanvasObject
	customTitle   fyne.CanvasObject
	titleHost     *fyne.Container
	customBarBg   *canvas.Rectangle
	maxBtn        *widget.Button
	maximized     bool
	resizeOverlay *fyne.Container
	search        *widget.Entry
	status        *widget.Label
	progress      *widget.ProgressBar
	progressInf   *widget.ProgressBarInfinite
	progressHost  *fyne.Container
	detailBar     *widget.Label
	bodyBg        *canvas.Rectangle
	notesBtn      *widget.Button
	refreshBtn    *widget.Button

	notes *notesPanel

	loginOverlay fyne.CanvasObject
	loginBg      *canvas.Rectangle
	loginQR      *canvas.Image
	loginStatus  *widget.Label
	loginRetry   *widget.Button
	loginHelp    *widget.Label
	loginActive  bool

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
	u.loginChip = newChip("微信读书 未登录", hex("#b45309"), nil)
	u.loginChip.Reserve("微信读书 未登录")
	u.kindleChip = newChip("Kindle 未连接", hex("#b91c1c"), nil)
	u.kindleChip.Reserve("Kindle 挂载失败")
	title := widget.NewLabelWithStyle("Kindle × 微信读书 同步工具", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.search = widget.NewEntry()
	u.search.OnChanged = func(string) { u.renderCatalog() }
	u.refreshBtn = widget.NewButtonWithIcon("刷新", theme.ViewRefreshIcon(), func() { u.refreshCatalog(true) })
	u.notesBtn = widget.NewButtonWithIcon("笔记同步", theme.DocumentIcon(), u.syncSelectedNotes)
	toolbar := container.NewHBox(u.notesBtn, u.refreshBtn, widget.NewLabel("搜索:"),
		container.NewGridWrap(fyne.NewSize(220, 36), u.search))
	icon := canvas.NewImageFromResource(appIcon())
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(24, 24))
	topLeft := container.NewHBox(icon, title)
	topRight := container.NewHBox(u.loginChip, u.kindleChip)
	u.legacyTop = container.NewBorder(nil, nil, topLeft, topRight)
	u.customTitle = u.buildCustomTitlebar()
	u.titleHost = container.NewStack(u.legacyTop)

	u.grid = container.New(&coverGridLayout{minWidth: 148, height: 256, gap: 8})
	u.emptyLabel = widget.NewLabel("还没有书；请连接 Kindle 或登录微信读书")
	u.empty = container.NewCenter(u.emptyLabel)
	u.empty.Hide()
	sidePad := func(width float32) fyne.CanvasObject {
		r := canvas.NewRectangle(color.Transparent)
		r.SetMinSize(fyne.NewSize(width, 1))
		return r
	}
	u.catalogView = container.NewStack(container.NewPadded(container.NewBorder(
		nil, nil, sidePad(4), sidePad(4), container.NewVScroll(u.grid),
	)), u.empty)

	u.detailBar = widget.NewLabel("选择一本书查看详情")
	u.detailBar.Truncation = fyne.TextTruncateEllipsis
	u.status = widget.NewLabel("准备中…")
	u.progress = widget.NewProgressBar()
	u.progress.Hide()
	u.progressInf = widget.NewProgressBarInfinite()
	u.progressInf.Hide()
	u.progressHost = container.NewStack(u.progress)
	progressBox := container.NewGridWrap(fyne.NewSize(190, 24), u.progressHost)
	statusRow := container.NewBorder(nil, nil, u.status, container.NewHBox(progressBox, newResizeSurface(u, 4)))
	bottom := container.NewVBox(widget.NewSeparator(), u.detailBar, statusRow)

	u.bodyBg = canvas.NewRectangle(hex("#0b1220"))
	u.loginBg = canvas.NewRectangle(hex("#0b1220"))
	u.loginQR = canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 320, 320)))
	u.loginQR.FillMode = canvas.ImageFillContain
	u.loginQR.SetMinSize(fyne.NewSize(320, 320))
	u.loginStatus = widget.NewLabelWithStyle("正在获取微信读书登录二维码…", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	u.loginStatus.Wrapping = fyne.TextWrapWord
	u.loginRetry = widget.NewButton("重新扫码", func() { u.beginLogin() })
	u.loginRetry.Hide()
	u.loginHelp = widget.NewLabel("")
	u.loginHelp.Alignment = fyne.TextAlignCenter
	u.loginHelp.Wrapping = fyne.TextWrapWord
	hint := widget.NewLabel("用微信扫码；成功后自动进入书架。")
	hint.Alignment = fyne.TextAlignCenter
	loginContent := container.NewCenter(container.NewVBox(
		u.loginStatus,
		container.NewCenter(u.loginQR),
		u.loginRetry,
		u.loginHelp,
		hint,
	))
	u.loginOverlay = container.NewStack(u.loginBg, loginContent)
	u.loginOverlay.Hide()
	u.buildNotesPanel()
	body := container.NewStack(u.bodyBg, u.catalogView, u.notes.overlay, u.loginOverlay)

	u.updateDeviceChip()
	u.applyTheme()
	u.resizeOverlay = newResizeOverlay(u)
	u.resizeOverlay.Hide()
	base := container.NewBorder(
		container.NewVBox(u.titleHost, toolbar, widget.NewSeparator()),
		bottom, nil, nil, body,
	)
	u.root = container.NewStack(base, u.resizeOverlay)
}

func (u *ui) toggleTheme() {
	u.dark = !u.dark
	variant := theme.VariantLight
	if u.dark {
		variant = theme.VariantDark
	}
	u.app.Settings().SetTheme(newInkTheme(variant))
	u.app.Preferences().SetBool("dark", u.dark)
	u.applyTheme()
	applyWindowsTitleBar(u.win.Title(), u.dark)
}

func (u *ui) applyTheme() {
	if u.bodyBg != nil {
		fill := "#0b1220"
		if !u.dark {
			fill = "#f8fafc"
		}
		u.bodyBg.FillColor = hex(fill)
		u.bodyBg.Refresh()
	}
	if u.loginBg != nil {
		fill := "#0b1220"
		if !u.dark {
			fill = "#f8fafc"
		}
		u.loginBg.FillColor = hex(fill)
		u.loginBg.Refresh()
	}
	for _, card := range u.cards {
		card.applyTheme()
	}
	if u.customBarBg != nil {
		u.customBarBg.FillColor = theme.Color(theme.ColorNameBackground)
		u.customBarBg.Refresh()
	}
	u.updateMaximizeIcon()
	u.applyNotesTheme()
}

func (u *ui) updateDeviceChip() {
	if u.kindleChip == nil {
		return
	}
	label, fill := "Kindle 已连接", hex("#15803d")
	if u.svc.RootPath() == "" {
		label, fill = "Kindle 未连接", hex("#b91c1c")
	}
	u.kindleChip.Set(label, fill)
	if u.customKindle != nil {
		u.customKindle.Set(label, fill)
	}
}

func (u *ui) start() {
	u.updateLoginChip()
	u.updateDeviceChip()
	if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1" {
		u.refreshCatalog(u.svc.HasSession())
	}
	go u.pollUSB()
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
	u.loginActive = false
	if u.login != nil {
		u.login.Stop()
		u.login = nil
	}
	u.loginMu.Unlock()
}

func (u *ui) setLoginChip(label string, fill color.Color) {
	if u.loginChip != nil {
		u.loginChip.Set(label, fill)
	}
	if u.customLogin != nil {
		u.customLogin.Set(label, fill)
	}
}

func (u *ui) updateLoginChip() {
	u.loginMu.Lock()
	active := u.loginActive
	u.loginMu.Unlock()
	label, fill := "微信读书 已登录", hex("#15803d")
	if active {
		label, fill = "微信读书 登录中", hex("#b45309")
	} else if !u.svc.HasSession() {
		label, fill = "微信读书 未登录", hex("#b45309")
	}
	u.setLoginChip(label, fill)
}

func (u *ui) setStatus(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fyne.Do(func() { u.status.SetText(msg) })
}

func (u *ui) indeterminate(label string) {
	fyne.Do(func() {
		u.progress.Hide()
		if u.progressInf != nil {
			u.progressInf.Show()
			u.progressInf.Start()
			if u.progressHost != nil {
				u.progressHost.Objects = []fyne.CanvasObject{u.progressInf}
				u.progressHost.Refresh()
			}
		}
		if label != "" {
			u.status.SetText(label)
		}
	})
}

func (u *ui) setProgress(done, total int, label string) {
	fyne.Do(func() {
		if total <= 0 {
			u.hideProgress()
			return
		}
		if u.progressInf != nil {
			u.progressInf.Stop()
			u.progressInf.Hide()
		}
		if u.progressHost != nil {
			u.progressHost.Objects = []fyne.CanvasObject{u.progress}
			u.progressHost.Refresh()
		}
		u.progress.Show()
		u.progress.SetValue(float64(done) / float64(total))
		if total > 0 {
			queue := ""
			u.jobsMu.Lock()
			if len(u.queued) > 0 {
				queue = fmt.Sprintf("  ·  队列 %d", len(u.queued))
			}
			u.jobsMu.Unlock()
			u.status.SetText(fmt.Sprintf("下载 EPUB %d/%d 章  %s%s", done, total, label, queue))
		}
	})
}

func (u *ui) hideProgress() {
	if u.progressInf != nil {
		u.progressInf.Stop()
		u.progressInf.Hide()
	}
	u.progress.Hide()
	if u.progressHost != nil {
		u.progressHost.Objects = []fyne.CanvasObject{u.progress}
		u.progressHost.Refresh()
	}
}

func (u *ui) setBusy(busy bool) {
	fyne.Do(func() {
		if u.refreshBtn == nil {
			return
		}
		if busy {
			if u.notesBtn != nil {
				u.notesBtn.Disable()
			}
			u.refreshBtn.Disable()
		} else {
			if u.notesBtn != nil {
				u.notesBtn.Enable()
			}
			u.refreshBtn.Enable()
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
	u.setBusy(true)
	go func() {
		books, err := u.svc.Catalog(withRemote)
		fyne.Do(func() {
			u.applyCatalog(books)
			u.hideProgress()
			u.setBusy(false)
			if err != nil {
				if weread.APIDisabled(err.Error()) {
					u.setStatus("微信读书 API 未开启；请按弹窗提示开通")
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
			card.showCover(img)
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
	var keep *model.Book
	for _, b := range filtered {
		if b.BookID == selectedID {
			keep = b
			break
		}
	}
	if keep != nil {
		u.selectBook(keep)
	} else if len(filtered) > 0 {
		u.selectBook(filtered[0])
	} else {
		u.selected = nil
		u.showEmptyDetail()
	}
}

func (u *ui) catalogStatus() string {
	inWeRead := 0
	for _, b := range u.catalog {
		if b.InWeRead {
			inWeRead++
		}
	}
	if u.svc.RootPath() == "" {
		return fmt.Sprintf("微信读书 %d 本；Kindle 未连接，本地状态暂不可用", inWeRead)
	}
	return fmt.Sprintf("微信读书 %d 本；Kindle 已连接", inWeRead)
}

func (u *ui) showEmptyDetail() {
	if u.detailBar != nil {
		u.detailBar.SetText("选择一本书查看详情")
	}
}

func (u *ui) selectBook(b *model.Book) {
	u.selected = b
	for id, card := range u.cards {
		card.setSelected(id == b.BookID)
	}
	if u.detailBar != nil {
		u.detailBar.SetText(bookDetailLine(b, u.svc.RootPath()))
	}
}

func bookDetailLine(b *model.Book, root string) string {
	ko := "未下载"
	if b.OnKOReader {
		ko = "已缓存"
	}
	kindle := "Kindle 未连接"
	if root != "" {
		kindle = b.Status
		if kindle == "" {
			kindle = "未下载"
		}
	}
	sync := "—"
	if b.NotesCount > 0 {
		sync = "已同步"
		if len(b.NewNotes) > 0 {
			sync = fmt.Sprintf("未同步%d", len(b.NewNotes))
		}
	}
	author := b.Author
	if author == "" {
		author = "—"
	}
	return fmt.Sprintf("%s  |  %s  |  KoReader: %s  |  Kindle: %s  |  笔记 本地%d / 云端%d  |  %s",
		b.Title, author, ko, kindle, b.NotesCount, b.WereadNotes, sync)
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
	if start {
		u.setStatus("%s", verb)
		u.setBusy(true)
	} else {
		u.setStatus("已加入队列（%d 项）：%s", remaining, verb)
	}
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
			u.setBusy(false)
			return
		}
		j := u.queued[0]
		u.queued = u.queued[1:]
		u.active = j
		u.jobsMu.Unlock()

		u.setBusy(true)
		u.runJob(j)

		u.jobsMu.Lock()
		u.active = nil
		closed := u.closed
		u.jobsMu.Unlock()
		j.cancel()
		if closed {
			return
		}
		u.refreshCatalog(true)
	}
}

func (u *ui) runJob(j *job) {
	b := j.book
	switch j.target {
	case "koreader":
		u.setStatus("正在下载到 KoReader…%s", b.Title)
		if _, err := u.svc.Download(j.ctx, b, u.setProgress); err != nil {
			u.jobError("下载到 KOReader 失败", err)
			return
		}
		u.setStatus("已下载到 KoReader: %s", b.Title)
	case "kindle":
		if u.svc.RootPath() == "" {
			u.indeterminate("Kindle 未连接，正在下载并转换为 AZW3…")
			u.setStatus("Kindle 未连接，正在下载并转换为 AZW3：%s", b.Title)
			if err := u.svc.PrepareKindle(j.ctx, b); err != nil {
				u.jobError("下载/转换失败", err)
				return
			}
			u.setStatus("AZW3 已生成并暂存；连接 Kindle 后点击 Kindle 图标推送")
			return
		}
		u.indeterminate("正在转换并推送到 Kindle…")
		u.setStatus("正在转换并推送到 Kindle…")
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
		u.indeterminate("正在删除 KoReader 缓存…")
		u.setStatus("正在删除 KoReader 缓存…")
		if err := u.svc.DeleteKOReader(b); err != nil {
			u.jobError("删除失败", err)
			return
		}
		u.setStatus("已删除 KoReader 缓存")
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
	case "sync-both":
		u.syncBoth(j)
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
	root := u.svc.RootPath()
	if root == "" && b.EPUBPath != "" {
		u.setStatus("EPUB 已下载到本地；连接 Kindle 后点击 KoReader 图标推送")
		return
	}
	if b.OnKOReader && root != "" {
		dialog.ShowConfirm("删除 KoReader 缓存", fmt.Sprintf("删除《%s》的 KoReader EPUB？", b.Title), func(ok bool) {
			if ok {
				u.enqueue(b, "delete-koreader", "正在删除 KoReader 缓存…")
			}
		}, u.win)
		return
	}
	if root == "" {
		u.enqueue(b, "koreader", "Kindle 未连接，先下载 EPUB 到本地…")
		return
	}
	u.enqueue(b, "koreader", "正在下载到 KoReader…")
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
		dialog.ShowConfirm("删除 Kindle 文件",
			fmt.Sprintf("删除《%s》的 Kindle AZW3 及阅读进度/笔记？\n此操作会删除 .sdr 目录。", b.Title),
			func(ok bool) {
				if ok {
					u.enqueue(b, "delete-kindle", "正在删除 Kindle 文件…")
				}
			}, u.win)
		return
	}
	if u.svc.RootPath() == "" {
		u.enqueue(b, "kindle", "Kindle 未连接，先下载并转换为 AZW3…")
		return
	}
	u.enqueue(b, "kindle", "正在转换并推送到 Kindle…")
}

func (u *ui) toggleNotes(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if u.svc.RootPath() == "" {
		dialog.ShowInformation("Kindle 未连接", "请先连接 Kindle USB。", u.win)
		return
	}
	if b.Shelf == "" {
		dialog.ShowInformation("没有 Kindle 文件", "Kindle 原生书架没有该书；先推送到 Kindle。", u.win)
		return
	}
	if b.NotesCount == 0 {
		dialog.ShowInformation("没有笔记", "没有 Kindle 笔记；需先在原生阅读器划线或写笔记。", u.win)
		return
	}
	if len(b.NewNotes) == 0 {
		dialog.ShowInformation("没有新笔记", "这本书的笔记都已同步。", u.win)
		return
	}
	if b.EPUBPath == "" {
		dialog.ShowError(fmt.Errorf("无法定位笔记章节。"), u.win)
		return
	}
	if !u.requireUploadLogin() {
		return
	}
	dialog.ShowConfirm("同步笔记", fmt.Sprintf("上传 %d 条新笔记到微信读书？", len(b.NewNotes)), func(ok bool) {
		if ok {
			u.enqueue(b, "notes", "正在同步笔记…")
		}
	}, u.win)
}

func (u *ui) requireUploadLogin() bool {
	if omni.LoggedIn(u.svc.Paths.StateDir) {
		return true
	}
	dialog.ShowInformation("微信读书未登录", "请先扫码登录，再上传笔记。", u.win)
	u.showLogin()
	return false
}

func (u *ui) syncSelectedNotes() {
	b := u.selected
	if b == nil {
		dialog.ShowInformation("没有选中的书", "先选择一本书，再同步笔记。", u.win)
		return
	}
	canPull := u.svc.HasSession()
	canPush := u.svc.RootPath() != "" && b.Shelf != "" && len(b.NewNotes) > 0
	if !canPull && !canPush {
		dialog.ShowInformation("没有可同步的笔记", "微信读书未登录，Kindle 也没有待上传笔记。", u.win)
		return
	}
	if canPush && !canPull {
		dialog.ShowInformation("微信读书未登录", "上传 Kindle 笔记前请先扫码登录。", u.win)
		u.showLogin()
		return
	}
	var lines []string
	if canPull {
		lines = append(lines, "微信读书 → 本地：拉取我的笔记与书友公开内容")
	}
	if canPush {
		lines = append(lines, fmt.Sprintf("本地 → 微信读书：上传 %d 条 Kindle 笔记", len(b.NewNotes)))
	}
	lines = append(lines, "", "上传会写入微信读书账号；拉取不修改原书。")
	dialog.ShowConfirm("笔记同步", strings.Join(lines, "\n"), func(ok bool) {
		if ok {
			u.enqueue(b, "sync-both", "正在双向同步笔记…")
		}
	}, u.win)
}

func (u *ui) syncBoth(j *job) {
	b := j.book
	pulled, public := 0, 0
	var pullErr, publicErr error
	if u.svc.HasSession() {
		u.indeterminate("正在拉取微信读书笔记…")
		anns, err := u.svc.PullNotes(j.ctx, b)
		if err != nil {
			pullErr = err
		} else {
			pulled = len(anns)
		}
		u.indeterminate("正在拉取书友公开内容…")
		publicAnns, err := u.svc.PullPublicNotes(j.ctx, b)
		if err != nil {
			publicErr = err
		}
		public = len(publicAnns)
	}
	warning := ""
	if publicErr != nil {
		warning = "；书友内容警告：" + publicErr.Error()
	}
	if pullErr != nil {
		msg := fmt.Sprintf("拉取我的笔记失败：%v；书友公开内容 %d 条%s", pullErr, public, warning)
		u.setStatus("%s", msg)
		fyne.Do(func() { dialog.ShowError(fmt.Errorf("%s", msg), u.win) })
		return
	}
	if u.svc.RootPath() == "" || b.Shelf == "" || len(b.NewNotes) == 0 {
		u.setStatus("已拉取 %d 条我的笔记 · %d 条书友公开内容%s；没有待上传的 Kindle 笔记", pulled, public, warning)
		return
	}
	u.indeterminate("正在上传 Kindle 笔记…")
	_, records, err := u.svc.Notes(b)
	if err != nil {
		u.jobError("导出 Kindle 笔记失败", err)
		return
	}
	ok, skipped, failed, err := u.svc.Upload(b, records)
	if err != nil {
		u.jobError("上传笔记失败", err)
		return
	}
	u.setStatus("笔记双向同步完成：我的 %d 条 · 书友 %d 条；上传成功 %d，跳过 %d，失败 %d%s", pulled, public, ok, skipped, failed, warning)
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
	if u.loginActive {
		u.loginMu.Unlock()
		return
	}
	u.loginActive = true
	u.loginMu.Unlock()
	u.setLoginChip("微信读书 登录中", hex("#b45309"))
	u.loginStatus.SetText("正在获取微信读书登录二维码…")
	u.loginRetry.Hide()
	u.loginHelp.SetText("")
	u.loginQR.Image = image.NewRGBA(image.Rect(0, 0, 320, 320))
	u.loginQR.Show()
	u.loginQR.Refresh()
	u.catalogView.Hide()
	u.loginOverlay.Show()
	u.beginLogin()
}

func (u *ui) beginLogin() {
	u.loginMu.Lock()
	if u.login != nil || u.loginStarting {
		u.loginMu.Unlock()
		return
	}
	u.loginStarting = true
	u.loginMu.Unlock()
	u.loginRetry.Hide()
	u.loginHelp.SetText("")
	u.loginQR.Image = image.NewRGBA(image.Rect(0, 0, 320, 320))
	u.loginQR.Show()
	u.loginQR.Refresh()
	u.loginStatus.SetText("正在获取微信读书登录二维码…")
	go func() {
		login, err := u.svc.StartLogin()
		fyne.Do(func() {
			u.loginMu.Lock()
			u.loginStarting = false
			active := u.loginActive
			if active && err == nil {
				u.login = login
			}
			u.loginMu.Unlock()
			if !active {
				if login != nil {
					login.Stop()
				}
				return
			}
			if err != nil {
				u.loginStatus.SetText("登录启动失败：" + err.Error())
				u.loginRetry.Show()
				return
			}
			go u.pollLogin(login)
		})
	}()
}

func (u *ui) pollLogin(login *omni.LoginSession) {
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
			u.loginFailed("登录超时（180 秒）。请重试。")
			return
		case <-ticker.C:
			lines := login.QR()
			if len(lines) != last && len(lines) > 0 {
				last = len(lines)
				img := qrImage(lines)
				if img != nil {
					fyne.Do(func() {
						u.loginQR.Image = img
						u.loginQR.Show()
						u.loginQR.Refresh()
						u.loginStatus.SetText("微信扫码登录，成功后自动继续")
					})
				}
			}
			select {
			case <-login.Done():
				err := login.Err()
				u.loginMu.Lock()
				still := u.loginActive && u.login == login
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
						u.loginActive = false
						u.loginMu.Unlock()
						u.loginOverlay.Hide()
						u.catalogView.Show()
						u.updateLoginChip()
						u.setStatus("登录成功，正在读取微信读书书架…")
					})
					go func() {
						u.svc.ReloadSession()
						fyne.Do(func() {
							u.updateLoginChip()
							if u.svc.HasSession() {
								u.refreshCatalog(true)
								return
							}
							u.loginMu.Lock()
							u.loginActive = true
							u.loginMu.Unlock()
							u.catalogView.Hide()
							u.loginOverlay.Show()
							u.loginFailed("登录成功，但登录态加载失败；请重新扫码")
						})
					}()
					return
				}
				u.loginFailed(login.ErrorText())
				return
			default:
			}
		}
	}
}

func (u *ui) loginFailed(detail string) {
	u.loginMu.Lock()
	u.loginActive = false
	u.login = nil
	u.loginMu.Unlock()
	u.setLoginChip("微信读书 未登录", hex("#b45309"))
	api := weread.APIDisabled(detail)
	msg := strings.TrimSpace(detail)
	if msg == "" {
		msg = "微信读书登录返回非零退出码"
	}
	fyne.Do(func() {
		u.loginStatus.SetText("登录失败；可重试")
		u.loginQR.Hide()
		u.loginHelp.SetText("登录失败\n\n" + msg + "\n\n点击「重新扫码」")
		u.loginRetry.Show()
		if api {
			u.loginStatus.SetText("微信读书 API 未开启；请按提示开通后重试")
			dialog.ShowInformation("微信读书 API 未开启", weread.APIHelp, u.win)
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
			fyne.Do(u.updateDeviceChip)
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
		fyne.Do(func() { u.kindleChip.Set("Kindle 连接中…", hex("#b45309")) })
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
					u.kindleChip.Set("Kindle 挂载失败", hex("#b91c1c"))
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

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
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	_ "golang.org/x/image/bmp"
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
	win.CenterOnScreen()
	win.SetCloseIntercept(ui.handleClose)
	ui.setupTray()
	ui.start()
	a.Lifecycle().SetOnStarted(func() {
		// The hidden infinite progress bar starts animating as soon as the
		// stack layout creates its renderer; stop it until a job needs it.
		ui.progressInf.Stop()
		applyWindowsTitleBar(win.Title(), ui.dark)
		ui.tryCustomTitlebar()

	})
	win.ShowAndRun()
	return 0
}

type job struct {
	book   *model.Book
	target string
	ctx    context.Context
	cancel context.CancelFunc
	// cancelRequested is guarded by ui.jobsMu and lets the worker emit the
	// terminal status after the job retires. Without it, a confirmation that
	// lands just before completion can leave "正在取消" forever.
	cancelRequested bool
}

type ui struct {
	app fyne.App
	win fyne.Window
	svc *service.App

	root          fyne.CanvasObject
	grid          *fyne.Container
	gridLayout    *coverGridLayout
	catalogScroll *container.Scroll
	catalogView   fyne.CanvasObject
	empty         fyne.CanvasObject
	emptyLabel    *widget.Label
	cards         map[string]*bookCard
	catalog       []*model.Book
	selected      *model.Book
	catalogGen    atomic.Int64

	loginChip     *chip
	kindleChip    *chip
	customLogin   *chip
	customKindle  *chip
	avatar        *avatarButton
	customAvatar  *avatarButton
	profileName   string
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
	detailBtn     *widget.Button
	progressBtn   *widget.Button
	queueBtn      *widget.Button
	editDoneBtn   *widget.Button
	hint          *widget.Label

	detail    *detailPanel
	workspace *fyne.Container

	loginOverlay fyne.CanvasObject
	loginBg      *canvas.Rectangle
	loginQR      *canvas.Image
	loginStatus  *widget.Label
	loginRetry   *widget.Button
	loginHelp    *widget.Label
	loginActive  bool

	editMode       bool
	editStop       chan struct{}
	editPhase      float64
	deleteExcluded map[string]bool
	// deletedIDs is an authoritative UI overlay for books whose Kindle files
	// were deleted. Catalog scans may still carry a stale Shelf path while a
	// refresh is in flight; projecting this map keeps the card in "not
	// downloaded" mode until the user explicitly downloads it again.
	deletedIDs       map[string]bool
	deleting         map[string]bool
	deleteSuperseded map[string]bool
	// syncWarn is the only stored sync-badge state. Busy is derived from the
	// active/queued jobs so cancelling or finishing a job cannot leave an
	// ellipsis stuck on the cover.
	syncWarn map[string]string
	// Batch sync progress: the bottom bar shows current book and completed/
	// total count while chapter progress stays available inside the fraction.
	batchMu     sync.Mutex
	batchActive bool
	batchTotal  int
	batchDone   int
	batchIDs    map[string]bool
	batchTitle  string

	coverSem   chan struct{}
	coverMu    sync.Mutex
	coverCache map[string]image.Image

	progressMu         sync.Mutex
	progressDone       int
	progressTotal      int
	progressLabel      string
	progressTitle      string
	progressQueue      int
	progressBatch      bool
	progressBatchDone  int
	progressBatchTotal int
	progressBatchTitle string
	progressWant       bool
	progressSignal     chan struct{}
	progressStop       chan struct{}
	progressOnce       sync.Once
	progressStopOnce   sync.Once
	// Status text is a screen-reader/live-region surface; do not rewrite it
	// on every visual progress frame.
	progressStatusAt    time.Time
	progressStatusDone  int
	progressStatusTotal int

	jobsMu           sync.Mutex
	deleteWG         sync.WaitGroup
	deleteFileWG     sync.WaitGroup
	queued           []*job
	active           *job
	worker           bool
	closed           bool
	progressPlanning string // book ID whose progress plan read is in flight

	apiHelpShown bool

	loginMu       sync.Mutex
	login         *omni.LoginSession
	loginStarting bool
	mounting      bool
	mountWarn     bool

	dark         bool
	trayReady    bool
	quitting     atomic.Bool
	shutdownOnce sync.Once

	connMu           sync.Mutex
	loginKnown       bool
	loginConnected   bool
	deviceKnown      bool
	deviceConnected  bool
	lastConnectChime time.Time
}

func newUI(a fyne.App, win fyne.Window, svc *service.App) *ui {
	u := &ui{
		app: a, win: win, svc: svc,
		cards: map[string]*bookCard{}, coverSem: make(chan struct{}, 4),
		coverCache: map[string]image.Image{}, dark: true,
		deleteExcluded:   map[string]bool{},
		deletedIDs:       map[string]bool{},
		deleting:         map[string]bool{},
		deleteSuperseded: map[string]bool{},
		syncWarn:         map[string]string{},
		batchIDs:         map[string]bool{},
		progressSignal:   make(chan struct{}, 1),
		progressStop:     make(chan struct{}),
	}
	u.build()
	return u
}

func (u *ui) build() {
	u.loginChip = newChip("weread", "微信读书 未登录", hex("#6b7280"), nil)
	u.loginChip.Reserve("微信读书 未登录")
	u.kindleChip = newChip("kindle", "Kindle 未连接", hex("#6b7280"), nil)
	u.kindleChip.Reserve("Kindle 挂载失败")
	title := widget.NewLabelWithStyle("Kindle × 微信读书 同步工具", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.search = widget.NewEntry()
	u.search.SetPlaceHolder("书名或作者")
	u.search.OnChanged = func(string) { u.renderCatalog() }
	u.refreshBtn = widget.NewButtonWithIcon("刷新", theme.ViewRefreshIcon(), func() { u.refreshCatalog(true) })
	u.notesBtn = widget.NewButtonWithIcon("笔记同步", theme.DocumentIcon(), u.syncSelectedNotes)
	u.editDoneBtn = widget.NewButtonWithIcon("完成", theme.ConfirmIcon(), func() { u.exitEditMode() })
	u.editDoneBtn.Importance = widget.HighImportance
	u.editDoneBtn.Hide()
	u.avatar = newAvatarButton(u.showAccountMenu)
	u.hint = widget.NewLabel("单击封面查看详情")
	u.hint.SizeName = theme.SizeNameCaptionText
	u.hint.Importance = widget.MediumImportance
	// A fixed cell keeps a long hover hint from driving the window's minimum
	// width (Fyne grows the window to the toolbar's MinSize).
	u.hint.Truncation = fyne.TextTruncateEllipsis
	hintBox := container.NewGridWrap(fyne.NewSize(340, 24), u.hint)
	toolbar := container.NewHBox(u.notesBtn, u.refreshBtn, u.editDoneBtn, layout.NewSpacer(), hintBox,
		widget.NewLabel("搜索:"), container.NewGridWrap(fyne.NewSize(220, 36), u.search))
	icon := canvas.NewImageFromResource(appIcon())
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(24, 24))
	topLeft := container.NewHBox(icon, title)
	topRight := container.NewHBox(u.avatar, u.loginChip, u.kindleChip)
	u.legacyTop = container.NewBorder(nil, nil, topLeft, topRight)
	u.customTitle = u.buildCustomTitlebar()
	u.titleHost = container.NewStack(u.legacyTop)
	// The status chips are the natural place to start a login; make them
	// interactive without turning them into themed buttons.
	u.loginChip.onTap = u.onLogin
	if u.customLogin != nil {
		u.customLogin.onTap = u.onLogin
	}

	u.gridLayout = &coverGridLayout{minWidth: 148, height: 264, gap: 8}
	u.grid = container.New(u.gridLayout)
	u.emptyLabel = widget.NewLabel("还没有书；请连接 Kindle 或登录微信读书")
	u.emptyLabel.Wrapping = fyne.TextWrapWord
	u.emptyLabel.Alignment = fyne.TextAlignCenter
	u.empty = container.NewCenter(u.emptyLabel)
	u.empty.Hide()
	sidePad := func(width float32) fyne.CanvasObject {
		r := canvas.NewRectangle(color.Transparent)
		r.SetMinSize(fyne.NewSize(width, 1))
		return r
	}
	u.catalogScroll = container.NewVScroll(u.grid)
	u.catalogView = container.NewStack(container.NewPadded(container.NewBorder(
		nil, nil, sidePad(4), sidePad(4), u.catalogScroll,
	)), u.empty)

	u.detailBar = widget.NewLabel("单击封面查看详情")
	u.detailBar.Truncation = fyne.TextTruncateEllipsis
	u.detailBtn = widget.NewButtonWithIcon("查看详情", theme.NavigateNextIcon(), u.showSelectedDetail)
	u.detailBtn.Importance = widget.LowImportance
	u.detailBtn.Disable()
	u.progressBtn = widget.NewButtonWithIcon("同步进度", theme.UploadIcon(), u.pushSelectedProgress)
	u.progressBtn.Importance = widget.LowImportance
	u.progressBtn.Disable()
	u.queueBtn = widget.NewButtonWithIcon("下载队列", theme.ListIcon(), u.showQueueDialog)
	u.queueBtn.Importance = widget.LowImportance
	u.queueBtn.Disable()
	u.status = widget.NewLabel("准备中…")
	u.status.Truncation = fyne.TextTruncateEllipsis
	u.progress = widget.NewProgressBar()
	u.progress.Hide()
	u.progressInf = widget.NewProgressBarInfinite()
	u.progressInf.Hide()
	u.progressHost = container.NewStack(u.progress)
	progressBox := container.NewGridWrap(fyne.NewSize(190, 24), u.progressHost)
	statusRow := container.NewBorder(nil, nil, nil, container.NewHBox(progressBox, newResizeSurface(u, 4)),
		container.NewStack(u.status, newDoubleTapArea(u.showQueueDialog)))
	detailRow := container.NewBorder(nil, nil, nil, container.NewHBox(u.queueBtn, u.progressBtn, u.detailBtn), u.detailBar)
	paddedDetailRow := container.New(layout.NewCustomPaddedLayout(2, 2, 12, 12), detailRow)
	paddedStatusRow := container.New(layout.NewCustomPaddedLayout(2, 6, 12, 12), statusRow)
	bottom := container.NewVBox(widget.NewSeparator(), paddedDetailRow, paddedStatusRow)

	u.bodyBg = canvas.NewRectangle(hex("#0b1220"))
	u.loginBg = canvas.NewRectangle(hex("#0b1220"))
	u.loginQR = canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 320, 320)))
	u.loginQR.FillMode = canvas.ImageFillContain
	u.loginQR.SetMinSize(fyne.NewSize(320, 320))
	u.loginStatus = widget.NewLabelWithStyle("正在获取微信读书登录二维码…", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	u.loginStatus.Wrapping = fyne.TextWrapWord
	// Retry must go through showLogin: loginFailed clears loginActive, and
	// beginLogin would see an inactive session and stop the new login.
	u.loginRetry = widget.NewButton("重新扫码", func() { u.showLogin() })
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
	body := container.NewStack(u.bodyBg, u.catalogView, u.loginOverlay)
	u.buildDetailPanel()

	u.updateDeviceChip()
	u.applyTheme()
	u.resizeOverlay = newResizeOverlay(u)
	u.resizeOverlay.Hide()
	paddedToolbar := container.New(layout.NewCustomPaddedLayout(6, 6, 12, 12), toolbar)
	workspace := container.NewBorder(
		container.NewVBox(paddedToolbar, widget.NewSeparator()),
		bottom, nil, nil, body,
	)
	workspaceWithDetail := container.NewStack(workspace, u.detail.surface)
	u.workspace = workspaceWithDetail
	u.root = container.NewStack(
		container.NewBorder(u.titleHost, nil, nil, nil, workspaceWithDetail),
		u.resizeOverlay,
	)
	u.installDetailShortcuts()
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
	u.updateLoginChip()
	u.updateDeviceChip()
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
	if u.detail != nil {
		u.detail.applyTheme()
	}
}

// statusTone is the shared state language for both services: connected is
// green, disconnected gray, in-progress amber and failure red. The brand
// glyph carries identity; color never differs per service.
func statusTone(state chipState, dark bool) color.Color {
	switch state {
	case chipOn:
		if dark {
			return hex("#4ade80")
		}
		return hex("#166534")
	case chipBusy:
		if dark {
			return hex("#fbbf24")
		}
		return hex("#b45309")
	case chipError:
		if dark {
			return hex("#f87171")
		}
		return hex("#b91c1c")
	default:
		if dark {
			return hex("#94a3b8")
		}
		return hex("#475569")
	}
}

func (u *ui) updateDeviceChip() {
	if u.kindleChip == nil {
		return
	}
	state := chipOn
	label := "Kindle 已连接"
	if u.svc.RootPath() == "" {
		state, label = chipOff, "Kindle 未连接"
	}
	tone := statusTone(state, u.dark)
	u.kindleChip.SetStatus(label, tone, state)
	if u.customKindle != nil {
		u.customKindle.SetStatus(label, tone, state)
	}
	u.noteConnection("device", state == chipOn)
}

func (u *ui) start() {
	u.bindStatusTips()
	u.updateLoginChip()
	u.updateDeviceChip()
	if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1" {
		u.refreshCatalog(u.svc.HasSession())
		u.loadAvatar()
	} else if u.svc.HasSession() {
		u.refreshCatalog(true)
		u.loadAvatar()
	} else {
		u.showLogin()
	}
	go u.pollUSB()
}

func (u *ui) shutdown() {
	u.progressStopOnce.Do(func() { close(u.progressStop) })
	if u.editMode {
		u.editMode = false
		if u.editStop != nil {
			close(u.editStop)
			u.editStop = nil
		}
	}
	// Drop the window-scoped tooltip manager so its watch goroutine stops and
	// the map does not keep this UI/window tree alive after close.
	uiTooltipsMu.Lock()
	if tip := uiTooltips[u]; tip != nil {
		tip.Hide()
		delete(uiTooltips, u)
	}
	uiTooltipsMu.Unlock()
	u.jobsMu.Lock()
	u.closed = true
	active := u.active
	u.jobsMu.Unlock()
	if active != nil {
		active.cancel()
	}
	// A confirmed delete owns the filesystem until DeleteKindle returns.
	// Wait for that I/O (not for its UI callback, which may itself be queued
	// on this goroutine) so quitting cannot leave a half-deleted book.
	u.deleteFileWG.Wait()
	u.loginMu.Lock()
	u.loginActive = false
	if u.login != nil {
		u.login.Stop()
		u.login = nil
	}
	u.loginMu.Unlock()
}

// bindStatusTips attaches hover text to the icon-only status tiles; without
// the visible label this is the only way to read the exact state with a mouse.
func (u *ui) bindStatusTips() {
	m := u.tooltipManager()
	if m == nil {
		return
	}
	for _, c := range []*chip{u.loginChip, u.kindleChip, u.customLogin, u.customKindle} {
		if c != nil {
			c.tip.bind(m, c.label)
		}
	}
}

func (u *ui) setLoginChip(label string, state chipState) {
	tone := statusTone(state, u.dark)
	if u.loginChip != nil {
		u.loginChip.SetStatus(label, tone, state)
	}
	if u.customLogin != nil {
		u.customLogin.SetStatus(label, tone, state)
	}
}

func (u *ui) updateLoginChip() {
	u.loginMu.Lock()
	active := u.loginActive
	u.loginMu.Unlock()
	state, label := chipOn, "微信读书 已登录"
	if active {
		state, label = chipBusy, "微信读书 登录中"
	} else if !u.svc.HasSession() {
		state, label = chipOff, "微信读书 未登录"
	}
	u.setLoginChip(label, state)
	u.noteConnection("login", state == chipOn)
}

func (u *ui) setStatus(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fyne.Do(func() { u.status.SetText(msg) })
}

func (u *ui) indeterminate(label string) {
	u.progressMu.Lock()
	u.progressWant = false
	u.progressMu.Unlock()
	fyne.Do(func() {
		u.progressStatusAt = time.Time{}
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

func (u *ui) showBatchStep(done, total int, title, label string) {
	if total <= 0 {
		return
	}
	u.progressMu.Lock()
	u.progressWant = true
	u.progressStatusAt = time.Time{}
	u.progressMu.Unlock()
	fyne.Do(func() {
		if u.isClosed() {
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
		value := float64(done) / float64(total)
		if value < 0 {
			value = 0
		}
		if value > 1 {
			value = 1
		}
		u.progress.SetValue(value)
		current := done + 1
		if current > total {
			current = total
		}
		prefix := fmt.Sprintf("同步 %d/%d", current, total)
		if title != "" {
			prefix += "《" + title + "》"
		}
		if label != "" {
			prefix += " · " + label
		}
		u.status.SetText(prefix)
	})
}

func (u *ui) setProgress(done, total int, label string) {
	// Progress events arrive per chapter. Keep only the latest value and let
	// one UI pump render it; this is event-driven backpressure, not a polling
	// timer. If Fyne is busy, intermediate values collapse automatically.
	title := ""
	queue := 0
	u.jobsMu.Lock()
	if u.active != nil && u.active.book != nil {
		title = u.active.book.Title
	}
	queue = len(u.queued)
	u.jobsMu.Unlock()
	u.progressMu.Lock()
	batchActive, batchDone, batchTotal, batchTitle := u.batchSnapshot()
	u.progressDone, u.progressTotal, u.progressLabel = done, total, label
	u.progressTitle, u.progressQueue = title, queue
	u.progressBatch, u.progressBatchDone, u.progressBatchTotal, u.progressBatchTitle = batchActive, batchDone, batchTotal, batchTitle
	u.progressWant = total > 0
	u.progressMu.Unlock()
	u.progressOnce.Do(func() { go u.progressLoop() })
	select {
	case u.progressSignal <- struct{}{}:
	default:
	}
}

func (u *ui) progressLoop() {
	for {
		select {
		case <-u.progressStop:
			return
		case <-u.progressSignal:
		}
		if u.isClosed() {
			return
		}
		u.progressMu.Lock()
		done, total, label := u.progressDone, u.progressTotal, u.progressLabel
		title, queue := u.progressTitle, u.progressQueue
		batch := u.progressBatch
		batchDone, batchTotal, batchTitle := u.progressBatchDone, u.progressBatchTotal, u.progressBatchTitle
		u.progressMu.Unlock()
		// DoAndWait is intentional: the next event may overwrite the pending
		// value only after this frame was consumed. This bounds the UI queue
		// to one progress callback instead of one per chapter.
		fyne.DoAndWait(func() {
			u.renderProgress(done, total, label, title, queue, batch, batchDone, batchTotal, batchTitle)
		})
	}
}

func (u *ui) renderProgress(done, total int, label, title string, queue int, batch bool, batchDone, batchTotal int, batchTitle string) {
	if u.isClosed() {
		return
	}
	u.progressMu.Lock()
	want := u.progressWant
	u.progressMu.Unlock()
	if total <= 0 {
		u.hideProgress()
		return
	}
	if !want {
		// A stale determinate frame must not tear down a newer indeterminate
		// spinner. hideProgress() is the explicit terminal hide path.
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
	value := float64(done) / float64(total)
	prefix := ""
	statusKind := "下载 EPUB"
	if batch && batchTotal > 0 {
		value = (float64(batchDone) + float64(done)/float64(total)) / float64(batchTotal)
		current := batchDone + 1
		if current > batchTotal {
			current = batchTotal
		}
		prefix = fmt.Sprintf("同步 %d/%d", current, batchTotal)
		if batchTitle != "" {
			prefix += "《" + batchTitle + "》"
		}
		prefix += " · "
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	u.progress.SetValue(value)

	// The bar updates on every consumed frame, but the status label is also
	// an accessibility/live region. Announce at most ~4 times per second or
	// after a meaningful percentage change, and always announce completion.
	if total != u.progressStatusTotal {
		u.progressStatusAt = time.Time{}
		u.progressStatusTotal = total
	}
	step := total / 100
	if step < 1 {
		step = 1
	}
	delta := done - u.progressStatusDone
	if delta < 0 {
		delta = -delta
	}
	if done >= total || u.progressStatusAt.IsZero() ||
		time.Since(u.progressStatusAt) >= 250*time.Millisecond || delta >= step {
		if !batch {
			prefix = ""
			if title != "" {
				prefix = fmt.Sprintf("《%s》", title)
			}
		}
		queueText := ""
		if queue > 0 {
			queueText = fmt.Sprintf("  ·  队列 %d", queue)
		}
		u.status.SetText(fmt.Sprintf("%s%s %d/%d 章  %s%s", prefix, statusKind, done, total, label, queueText))
		u.progressStatusAt = time.Now()
		u.progressStatusDone = done
	}
}

func (u *ui) hideProgress() {
	u.progressMu.Lock()
	u.progressWant = false
	u.progressMu.Unlock()
	u.progressStatusAt = time.Time{}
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
			if u.progressBtn != nil {
				u.progressBtn.Disable()
			}
		} else if (u.detail == nil || !u.detail.visible) && !u.editMode {
			if u.notesBtn != nil {
				u.notesBtn.Enable()
			}
			u.refreshBtn.Enable()
			if u.progressBtn != nil && u.selected != nil {
				u.progressBtn.Enable()
			}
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
	gen := u.catalogGen.Add(1)
	go func() {
		books, err := u.svc.Catalog(withRemote)
		fyne.Do(func() {
			if gen != u.catalogGen.Load() {
				return
			}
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
					if strings.Contains(err.Error(), "登录态") || strings.Contains(err.Error(), "-2012") {
						u.showLogin()
					}
				}
				return
			}
			u.setStatus("%s", u.catalogStatus())
		})
	}()
}

// refreshCatalogLocal refreshes disk/state while a queue is running, without
// toggling the global busy state or touching the network.
func (u *ui) refreshCatalogLocal() {
	gen := u.catalogGen.Add(1)
	// Run the scan on the queue worker goroutine, not in a background
	// goroutine: Catalog reads App.State/App.Ledger maps, and the next queued
	// job writes them (RecordState/DeleteKindle/MarkNotesSynced). Overlapping
	// them can abort the process with a concurrent map read/write fatal error.
	books, err := u.svc.Catalog(false)
	fyne.Do(func() {
		if gen != u.catalogGen.Load() || err != nil {
			return
		}
		// Catalog(false) only sees the on-disk cache: it knows nothing about
		// the WeRead shelf, so applying it directly would drop shelf-only
		// books and clear InWeRead/progress until the final remote refresh.
		// Carry those fields over from the catalog already on screen.
		previous := make(map[string]*model.Book, len(u.catalog))
		for _, old := range u.catalog {
			previous[old.BookID] = old
		}
		seen := make(map[string]bool, len(books))
		for _, b := range books {
			seen[b.BookID] = true
			old := previous[b.BookID]
			if old == nil {
				continue
			}
			b.InWeRead = old.InWeRead
			if b.ReadingProgress == 0 && b.ReadingUpdated == 0 {
				b.ReadingProgress, b.ReadingUpdated = old.ReadingProgress, old.ReadingUpdated
			}
			// Catalog(false) only reads local metadata, which may not carry a
			// cover URL (older downloads). Keep the URL the remote refresh
			// already supplied so covers do not vanish while the queue runs.
			if b.CoverURL == "" {
				b.CoverURL = old.CoverURL
			}
		}
		for _, old := range u.catalog {
			if old.Source != "remote" || seen[old.BookID] {
				continue
			}
			// This entry was not re-scanned, so its file flags are a snapshot.
			// A delete job may just have removed the AZW3; re-stat before
			// carrying it over or the rebuilt card turns green again.
			carried := *old
			if carried.Shelf != "" {
				if info, err := os.Stat(carried.Shelf); err != nil || info.IsDir() || info.Size() == 0 {
					carried.Shelf = ""
					if carried.Status == "已入书架" {
						carried.Status = "未下载"
					}
				}
			}
			if carried.Staged != "" {
				if info, err := os.Stat(carried.Staged); err != nil || info.IsDir() || info.Size() == 0 {
					carried.Staged = ""
					if carried.Status == "已转换待复制" {
						carried.Status = "未下载"
					}
				}
			}
			// Recompute the cached local flag; carrying the old true value
			// after a delete leaves the cover in "downloaded" mode.
			carried.LocalAZW3 = carried.Shelf != ""
			if carried.Staged != "" {
				if info, err := os.Stat(carried.Staged); err == nil && !info.IsDir() && info.Size() > 0 {
					carried.LocalAZW3 = true
				}
			}
			books = append(books, &carried)
		}
		sort.SliceStable(books, func(i, j int) bool {
			return strings.ToLower(books[i].Title) < strings.ToLower(books[j].Title)
		})
		u.applyCatalog(books)
	})
}

func (u *ui) applyCatalog(books []*model.Book) {
	// A refresh that started before a delete can still carry the old Shelf
	// path. The delete overlay is authoritative until the user downloads the
	// book again, so project it onto every catalog snapshot before rendering.
	for _, b := range books {
		if b != nil && u.deletedIDs[b.BookID] {
			// Keep the paths so a failed delete can restore the original card.
			// LocalAZW3 is the only field the cover/detail UI trusts for the
			// downloaded state.
			b.LocalAZW3 = false
			b.Stale = false
			if b.EPUBPath != "" {
				b.Status = "待转换"
			} else {
				b.Status = "未下载"
			}
		}
	}
	u.catalog = books
	u.renderCatalog()
	u.refreshOpenDetail()
}

// refreshOpenDetail re-reads notes/public caches when a background job
// finishes while the detail sheet is open. Catalog rebuilds replace the book
// pointers, so update the sheet's pointer before loading.
func (u *ui) refreshOpenDetail() {
	d := u.detail
	if d == nil || !d.visible || d.book == nil {
		return
	}
	id := d.book.BookID
	for _, b := range u.catalog {
		if b.BookID != id {
			continue
		}
		d.book = b
		d.updateHeader()
		gen := d.gen.Load()
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			d.load(gen, b)
		}()
		return
	}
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
	for _, old := range u.cards {
		old.cancelLongPress()
	}
	u.cards = make(map[string]*bookCard, len(filtered))
	u.grid.Objects = u.grid.Objects[:0]
	for _, b := range filtered {
		card := newBookCard(u, b)
		if u.editMode && u.deleteExcluded[b.BookID] {
			card.setEditMode(false)
		}
		u.cards[b.BookID] = card
		u.grid.Add(card)
		u.loadCover(b, func(img image.Image) {
			card.showCover(img)
		})
	}
	// The old cards are gone; Fyne will not send MouseOut for a removed
	// object, so a visible tooltip would keep floating over the new grid.
	if tip := u.tooltipManager(); tip != nil {
		tip.Hide()
	}
	if u.detail != nil && u.detail.visible {
		for _, card := range u.cards {
			card.Disable()
		}
	}
	u.grid.Refresh()
	u.relayoutCatalog()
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

// relayoutCatalog re-measures the grid after cards change. The scroll
// container sizes its content from MinSize; a width-aware grid MinSize needs
// the laid-out width, so set it explicitly before refreshing the scroll bars.
func (u *ui) relayoutCatalog() {
	if u.grid == nil || u.gridLayout == nil {
		return
	}
	width := u.grid.Size().Width
	if width <= 0 && u.catalogScroll != nil {
		width = u.catalogScroll.Size().Width
	}
	if width <= 0 && u.win != nil && u.win.Canvas() != nil {
		width = u.win.Canvas().Size().Width - 32
	}
	if width > 0 {
		u.gridLayout.width = width
	}
	min := u.gridLayout.MinSize(u.grid.Objects)
	height := min.Height
	if u.catalogScroll != nil && u.catalogScroll.Size().Height > height {
		height = u.catalogScroll.Size().Height
	}
	if width > 0 {
		u.grid.Resize(fyne.NewSize(width, height))
	}
	if u.catalogScroll != nil {
		u.catalogScroll.Refresh()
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
		u.detailBar.SetText("单击封面查看详情")
	}
	if u.detailBtn != nil {
		u.detailBtn.Disable()
	}
	if u.progressBtn != nil {
		u.progressBtn.Disable()
	}
}

func (u *ui) updateBookDisplay(b *model.Book) {
	if b == nil {
		return
	}
	b.NotesOutOfSync = b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
	if b.NotesOutOfSync {
		b.Stale = true
		b.Status = "有更新"
	}
	if card := u.cards[b.BookID]; card != nil {
		card.refreshCounts()
	}
	u.selectBook(b)
}

func (u *ui) selectBook(b *model.Book) {
	if b == nil {
		u.showEmptyDetail()
		return
	}
	u.selected = b
	for id, card := range u.cards {
		card.setSelected(id == b.BookID)
	}
	if u.detailBar != nil {
		u.detailBar.SetText(bookDetailLine(b, u.svc.RootPath()))
	}
	if u.detailBtn != nil {
		if u.editMode || (u.detail != nil && u.detail.visible) {
			// The sheet owns the workspace; do not re-enable a covered button
			// that keyboard focus could still reach.
			u.detailBtn.Disable()
		} else {
			u.detailBtn.Enable()
		}
	}
	if u.progressBtn != nil {
		// setBusy disables 同步进度 while a job runs. selectBook is called on
		// every enqueue/selection, so it must not re-enable the button behind
		// setBusy's back: reading Kindle progress while an AZW3 is being
		// converted can hit half-written index files.
		u.jobsMu.Lock()
		busy := u.active != nil || len(u.queued) > 0
		u.jobsMu.Unlock()
		if busy || u.editMode || (u.detail != nil && u.detail.visible) {
			u.progressBtn.Disable()
		} else {
			u.progressBtn.Enable()
		}
	}
}

func (u *ui) setHint(text string) {
	if u.hint != nil {
		u.hint.SetText(text)
	}
}

func (u *ui) bookByID(id string) *model.Book {
	for _, b := range u.catalog {
		if b.BookID == id {
			return b
		}
	}
	return nil
}

func (u *ui) hideBookDetail() {
	if u.detail != nil {
		u.detail.hide()
	}
}

func (u *ui) showSelectedDetail() {
	if u.selected != nil {
		u.showBookDetail(u.selected, detailOverview)
	}
}

// moveCardFocus moves keyboard focus across the visible cover grid. Left/right
// stay on the same row; up/down move one row; edges clamp instead of wrapping.
func (u *ui) moveCardFocus(from *bookCard, key fyne.KeyName) {
	objs := u.grid.Objects
	idx := -1
	for i, obj := range objs {
		if obj == from {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	cols := u.gridLayout.columns(u.grid.Size().Width)
	if cols < 1 {
		cols = 1
	}
	next := idx
	switch key {
	case fyne.KeyLeft:
		if idx%cols > 0 {
			next = idx - 1
		}
	case fyne.KeyRight:
		if idx%cols < cols-1 && idx+1 < len(objs) {
			next = idx + 1
		}
	case fyne.KeyUp:
		next = idx - cols
	case fyne.KeyDown:
		next = idx + cols
	}
	if next < 0 {
		next = 0
	}
	if next >= len(objs) {
		next = len(objs) - 1
	}
	target, ok := objs[next].(*bookCard)
	if !ok || target == from {
		return
	}
	if u.win != nil && u.win.Canvas() != nil {
		u.win.Canvas().Focus(target)
	}
	u.selectBook(target.book)
}

func (u *ui) showBookDetail(b *model.Book, section detailSection) {
	if u.editMode {
		return
	}
	u.loginMu.Lock()
	loginActive := u.loginActive
	u.loginMu.Unlock()
	if u.detail == nil || loginActive {
		return
	}
	if u.detail.visible && u.detail.book != nil && b != nil &&
		u.detail.book.BookID == b.BookID && u.detail.section == section {
		return
	}
	u.detail.showBook(b, section)
}

func bookDetailLine(b *model.Book, root string) string {
	kindle := "Kindle 未连接"
	if root != "" {
		kindle = b.Status
		if kindle == "" {
			kindle = "未下载"
		}
	}
	sync := "—"
	switch {
	case len(b.NewNotes) > 0:
		sync = fmt.Sprintf("未同步%d", len(b.NewNotes))
	case b.WereadNotes > b.LocalNotes || b.PublicNotes > b.LocalPublicNotes:
		sync = "有云端更新"
	case b.WereadNotes < b.LocalNotes:
		sync = "有本地待上传"
	case b.NotesCount > 0:
		sync = "已同步"
	}
	author := b.Author
	if author == "" {
		author = "—"
	}
	line := fmt.Sprintf("%s  |  %s  |  Kindle: %s  |  笔记 本地%d / 云端%d / 书友%d  |  %s",
		b.Title, author, kindle, b.NotesCount, b.WereadNotes, b.PublicNotes, sync)
	if len(b.AliasPaths) > 0 {
		line += fmt.Sprintf("  |  ASIN 同名文件%d", len(b.AliasPaths))
	}
	return line
}

func (u *ui) loadCover(b *model.Book, apply func(image.Image)) {
	if b == nil || (b.BookID == "" && b.CoverURL == "") {
		return
	}
	// Key the memory cache by book and URL: the same book can be matched to a
	// refreshed cover URL, and keying by BookID alone would keep serving the
	// old image for the whole session.
	key := b.BookID + "\x00" + b.CoverURL
	u.coverMu.Lock()
	img := u.coverCache[key]
	u.coverMu.Unlock()
	if img != nil {
		apply(img)
		return
	}
	go func() {
		u.coverSem <- struct{}{}
		defer func() { <-u.coverSem }()
		// Cover still tries the on-disk cache (including legacy Python PNGs)
		// even when the catalog has no URL for this book.
		data, err := u.svc.Cover(context.Background(), b)
		if err != nil {
			return
		}
		decoded, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		u.coverMu.Lock()
		u.coverCache[key] = decoded
		u.coverMu.Unlock()
		fyne.Do(func() { apply(decoded) })
	}()
}

// ---------------------------------------------------------------- job queue

// jobTargetLabel names a queued/download target for the queue view.
func jobTargetLabel(target string) string {
	switch target {
	case "kindle":
		return "推送 Kindle"
	case "sync-full":
		return "笔记同步"
	case "force-update":
		return "更新 EPUB/AZW3"
	case "delete-kindle":
		return "删除 Kindle 文件"
	case "progress":
		return "同步阅读进度"
	default:
		return target
	}
}

// updateQueueButton reflects the active + queued task count in the bottom bar
// and enables the queue view only while there is something to show.
func (u *ui) updateQueueButton() {
	u.jobsMu.Lock()
	n := len(u.queued)
	if u.active != nil {
		n++
	}
	u.jobsMu.Unlock()
	fyne.Do(func() {
		if u.queueBtn == nil {
			return
		}
		if n > 0 {
			u.queueBtn.SetText(fmt.Sprintf("下载队列（%d）", n))
			u.queueBtn.Enable()
		} else {
			u.queueBtn.SetText("下载队列")
			u.queueBtn.Disable()
		}
	})
}

// requestCancel asks the worker to cancel the active job. The caller's
// confirmation may race with completion; recording the intent under jobsMu
// guarantees workerLoop either cancels before retirement or reports the
// terminal state after it.
func (u *ui) requestCancel(j *job) bool {
	u.jobsMu.Lock()
	if u.active != j {
		u.jobsMu.Unlock()
		return false
	}
	already := j.cancelRequested
	j.cancelRequested = true
	u.jobsMu.Unlock()
	if !already {
		j.cancel()
	}
	return true
}

// removeQueuedJob drops one waiting task by identity. The active task is not
// removable here; its row asks for confirmation and cancels the context.
func (u *ui) removeQueuedJob(j *job) bool {
	u.jobsMu.Lock()
	for i, queued := range u.queued {
		if queued != j {
			continue
		}
		u.queued = append(u.queued[:i], u.queued[i+1:]...)
		remaining := len(u.queued)
		u.jobsMu.Unlock()
		j.cancel()
		if j.target == "delete-kindle" {
			u.cancelDeletePending(j.book.BookID)
		} else {
			if j.target == "sync-full" {
				if done, total, ok := u.batchCancelJob(j.book.BookID); ok && total > 0 {
					u.showBatchStep(done, total, "", "已取消一本")
				}
			}
			u.repaintCard(j.book.BookID)
		}
		u.setStatus("已从下载列表移除：%s（队列剩 %d 项）", j.book.Title, remaining)
		u.updateQueueButton()
		return true
	}
	u.jobsMu.Unlock()
	return false
}

func (u *ui) showQueueDialog() {
	u.jobsMu.Lock()
	active := u.active
	queued := append([]*job(nil), u.queued...)
	u.jobsMu.Unlock()
	if active == nil && len(queued) == 0 {
		dialog.ShowInformation("下载队列", "当前没有正在下载或排队的任务。", u.win)
		return
	}
	rows := container.NewVBox(widget.NewLabel("正在下载与等待的任务（可单独取消）"))
	var dlg *dialog.CustomDialog
	closeDialog := func() {
		if dlg != nil {
			dlg.Hide()
		}
	}
	if active != nil {
		rows.Add(u.queueRow(active, true, closeDialog))
	}
	for _, j := range queued {
		rows.Add(u.queueRow(j, false, closeDialog))
	}
	content := container.NewVScroll(rows)
	content.SetMinSize(fyne.NewSize(520, 280))
	dlg = dialog.NewCustom("下载队列", "关闭", content, u.win)
	dlg.Resize(fyne.NewSize(560, 360))
	dlg.Show()
}

func (u *ui) queueRow(j *job, active bool, closeDialog func()) fyne.CanvasObject {
	state := "等待中"
	action := "移除"
	if active {
		state = "进行中"
		action = "取消"
	}
	title := j.book.Title
	label := widget.NewLabel(fmt.Sprintf("%s · %s · 《%s》", state, jobTargetLabel(j.target), title))
	label.Truncation = fyne.TextTruncateEllipsis
	btn := widget.NewButton(action, func() {
		if active {
			dialog.ShowConfirm("取消任务", fmt.Sprintf("《%s》正在处理，确定取消？", title), func(ok bool) {
				if !ok {
					return
				}
				if !u.requestCancel(j) {
					// The task finished while the dialog was open; cancelling a
					// finished context only leaves a stale "正在取消" status.
					// It may have failed or been cancelled, so do not claim success.
					if closeDialog != nil {
						closeDialog()
					}
					u.setStatus("任务已结束：%s", title)
					u.updateQueueButton()
					return
				}
				u.setStatus("正在取消：%s…", title)
				u.updateQueueButton()
				if closeDialog != nil {
					closeDialog()
				}
			}, u.win)
			return
		}
		if u.removeQueuedJob(j) {
			if closeDialog != nil {
				closeDialog()
			}
			return
		}
		// The queued row was promoted to the active job after this dialog was
		// built; removing it no longer applies. Close the stale dialog and say
		// so instead of leaving a button that silently does nothing.
		if closeDialog != nil {
			closeDialog()
		}
		u.setStatus("该任务已开始处理：%s", title)
		u.updateQueueButton()
	})
	btn.Importance = widget.LowImportance
	return container.NewBorder(nil, nil, nil, btn, label)
}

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
	u.enqueuePriority(b, target, verb, false)
}

// enqueueFront is for an explicit single-book action. It does not wait behind
// a batch sync that may already contain dozens of books.
func (u *ui) enqueueFront(b *model.Book, target, verb string) {
	u.enqueuePriority(b, target, verb, true)
}

func (u *ui) enqueuePriority(b *model.Book, target, verb string, front bool) {
	ctx, cancel := context.WithCancel(context.Background())
	copied := *b
	j := &job{book: &copied, target: target, ctx: ctx, cancel: cancel}
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		cancel()
		return
	}
	if target == "delete-kindle" || front {
		// Deletion is local and user-initiated: run it before queued syncs
		// and ask the active download/sync to stop so it starts promptly.
		if target == "delete-kindle" && u.active != nil {
			u.active.cancelRequested = true
			u.active.cancel()
		}
		u.queued = append([]*job{j}, u.queued...)
	} else {
		u.queued = append(u.queued, j)
	}
	start := !u.worker
	if start {
		u.worker = true
	}
	remaining := len(u.queued)
	u.jobsMu.Unlock()

	// A new download/sync owns the book again; clear a stale delete overlay.
	// A read-only progress action must not count as re-download.
	if target != "delete-kindle" && target != "progress" {
		if u.deleting[b.BookID] {
			u.deleteSuperseded[b.BookID] = true
			delete(u.deleteExcluded, b.BookID)
		}
		delete(u.deletedIDs, b.BookID)
		delete(u.syncWarn, b.BookID)
	}
	u.repaintCard(b.BookID)
	u.updateQueueButton()
	if start {
		u.setStatus("《%s》%s", b.Title, verb)
		u.setBusy(true)
	} else if target == "delete-kindle" {
		u.setStatus("删除已优先排队，当前任务完成后立即执行：《%s》", b.Title)
	} else if front {
		u.setStatus("已优先排队（%d 项）：《%s》%s", remaining, b.Title, verb)
	} else {
		u.setStatus("已加入队列（%d 项）：《%s》%s", remaining, b.Title, verb)
	}
	u.selectBook(b)
	if start {
		go u.workerLoop()
	}
}

// promoteJob moves an already queued per-book action to the head. This makes
// an explicit click feel immediate even when a batch sync is waiting.
func (u *ui) promoteJob(id, target string) bool {
	u.jobsMu.Lock()
	for i, j := range u.queued {
		if j.book == nil || j.book.BookID != id || j.target != target {
			continue
		}
		if i > 0 {
			copy(u.queued[1:i+1], u.queued[:i])
			u.queued[0] = j
		}
		u.jobsMu.Unlock()
		u.updateQueueButton()
		return true
	}
	u.jobsMu.Unlock()
	return false
}

// syncPending derives the cover busy state from the job queue. Keeping this
// as derived state means cancel/remove/finish paths cannot forget to clear a
// stored flag.
func (u *ui) syncPending(id string) bool {
	if id == "" {
		return false
	}
	isSync := func(target string) bool {
		return target == "sync-full" || target == "force-update"
	}
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book != nil && u.active.book.BookID == id && isSync(u.active.target) {
		return true
	}
	for _, j := range u.queued {
		if j.book != nil && j.book.BookID == id && isSync(j.target) {
			return true
		}
	}
	return false
}

func (u *ui) repaintCard(id string) {
	if card := u.cards[id]; card != nil {
		card.applyCoverState()
	}
}

func (u *ui) startSyncBatch(plans []syncPlan) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	u.batchActive = len(plans) > 0
	u.batchTotal = len(plans)
	u.batchDone = 0
	u.batchTitle = ""
	u.batchIDs = make(map[string]bool, len(plans))
	for _, p := range plans {
		if p.book != nil {
			u.batchIDs[p.book.BookID] = true
		}
	}
}

func (u *ui) batchStartJob(b *model.Book) (done, total int, ok bool) {
	if b == nil {
		return 0, 0, false
	}
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if !u.batchActive || !u.batchIDs[b.BookID] {
		return 0, 0, false
	}
	u.batchTitle = b.Title
	return u.batchDone, u.batchTotal, true
}

func (u *ui) batchFinishJob(id string) (done, total int, ok bool) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if !u.batchIDs[id] {
		return 0, 0, false
	}
	delete(u.batchIDs, id)
	if u.batchActive {
		u.batchDone++
	}
	done, total = u.batchDone, u.batchTotal
	if done >= total {
		u.batchActive = false
	}
	return done, total, true
}

func (u *ui) batchCancelJob(id string) (done, total int, ok bool) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if !u.batchIDs[id] {
		return 0, 0, false
	}
	delete(u.batchIDs, id)
	u.batchTotal--
	if u.batchDone > u.batchTotal {
		u.batchDone = u.batchTotal
	}
	done, total = u.batchDone, u.batchTotal
	if total <= 0 || done >= total {
		u.batchActive = false
	}
	return done, total, true
}

func (u *ui) batchSnapshot() (active bool, done, total int, title string) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	return u.batchActive, u.batchDone, u.batchTotal, u.batchTitle
}

// cancelDeletePending restores a card when a queued delete is removed before
// it starts. The files were never touched, so re-stat the known paths rather
// than leaving the optimistic "not downloaded" overlay in place.
func (u *ui) cancelDeletePending(id string) {
	delete(u.deletedIDs, id)
	delete(u.deleteExcluded, id)
	delete(u.deleting, id)
	delete(u.deleteSuperseded, id)
	b := u.catalogBook(id)
	if b == nil {
		return
	}
	shelfOK := shelfReady(b.Shelf)
	stagedOK := shelfReady(b.Staged)
	b.LocalAZW3 = shelfOK || stagedOK
	switch {
	case shelfOK:
		b.Status = "已入书架"
	case stagedOK:
		b.Status = "已转换待复制"
	case b.EPUBPath != "":
		b.Status = "待转换"
	default:
		b.Status = "未下载"
	}
	if card := u.cards[id]; card != nil {
		card.book = b
		card.refreshCounts()
		card.setEditMode(u.editMode)
	}
	u.repaintBook(b)
}

func (u *ui) isClosed() bool {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	return u.closed
}

func (u *ui) workerLoop() {
	for {
		u.jobsMu.Lock()
		if len(u.queued) == 0 {
			u.worker = false
			u.jobsMu.Unlock()
			u.updateQueueButton()
			u.setBusy(false)
			return
		}
		j := u.queued[0]
		u.queued = u.queued[1:]
		u.active = j
		u.jobsMu.Unlock()
		u.updateQueueButton()

		u.setBusy(true)
		u.runJob(j)
		if done, total, ok := u.batchFinishJob(j.book.BookID); ok {
			u.showBatchStep(done, total, "", "已完成")
		}

		u.jobsMu.Lock()
		u.active = nil
		closed := u.closed
		cancelRequested := j.cancelRequested
		u.jobsMu.Unlock()
		// Repaint after active is cleared: syncPending must no longer see this
		// job as running. A same-book sync still in queued keeps the busy state.
		u.finishJobUI(j.book.BookID, j.target)
		u.updateQueueButton()
		j.cancel()
		if cancelRequested {
			// The job may have succeeded before the cancellation landed; do
			// not leave the "正在取消" hint as the final status either way.
			u.setStatus("任务已结束：%s", j.book.Title)
		}
		if closed {
			return
		}
		u.jobsMu.Lock()
		more := len(u.queued) > 0
		u.jobsMu.Unlock()
		// Apply the on-disk result now instead of waiting for the network
		// shelf fetch: deleting a Kindle AZW3 (or finishing any job) must be
		// visible immediately. The local snapshot is queued first, so the
		// remote refresh below starts only after it has been applied.
		// A full grid rebuild per queued book is expensive and makes the UI
		// sluggish during long syncs. Deletes still repaint immediately via
		// applyKindleDeleted; otherwise refresh once when the queue drains.
		if j.target == "delete-kindle" || !more {
			u.refreshCatalogLocal()
		}
		if !more {
			fyne.Do(func() { u.refreshCatalog(true) })
		}
	}
}

// jobProgress drops late chapter callbacks from a cancelled or superseded
// job. Without this gate, an old worker can re-show the progress bar after
// the next job has switched to indeterminate mode.
func (u *ui) jobProgress(j *job) func(done, total int, label string) {
	return func(done, total int, label string) {
		if j == nil || j.ctx.Err() != nil {
			return
		}
		u.jobsMu.Lock()
		current := u.active == j
		u.jobsMu.Unlock()
		if !current {
			return
		}
		u.setProgress(done, total, label)
	}
}

func (u *ui) runJob(j *job) {
	b := j.book
	progress := u.jobProgress(j)
	switch j.target {
	case "kindle":
		if u.svc.RootPath() == "" {
			u.indeterminate("Kindle 未连接，正在下载并转换为 AZW3…")
			u.setStatus("Kindle 未连接，正在下载并转换为 AZW3：%s", b.Title)
			if err := u.svc.PrepareKindle(j.ctx, b); err != nil {
				u.jobError("下载/转换失败", err)
				return
			}
			u.applyBookArtifact(b)
			u.setStatus("AZW3 已生成并暂存；连接 Kindle 后点击 Kindle 图标推送")
			return
		}
		u.indeterminate(fmt.Sprintf("正在转换并推送到 Kindle：%s", b.Title))
		u.setStatus("正在转换并推送到 Kindle：%s", b.Title)
		if b.EPUBPath == "" {
			if _, err := u.svc.Download(j.ctx, b, progress); err != nil {
				u.jobError("下载失败", err)
				return
			}
		}
		if err := u.svc.Convert(j.ctx, b, progress); err != nil {
			u.jobError("转换失败", err)
			return
		}
		u.applyBookArtifact(b)
		u.setStatus("已推送到 Kindle：%s", b.Title)
	case "force-update":
		u.indeterminate(fmt.Sprintf("正在强制更新 EPUB/AZW3：%s", b.Title))
		if err := u.svc.ForceUpdate(j.ctx, b, progress); err != nil {
			u.jobError("强制更新失败", err)
			return
		}
		u.applyBookRefreshed(b)
		u.setStatus("EPUB/AZW3 已强制更新：%s", b.Title)
	case "delete-kindle":
		u.indeterminate("正在删除 Kindle 文件…")
		u.setStatus("正在删除 Kindle 文件：%s", b.Title)
		if err := u.svc.DeleteKindle(b); err != nil {
			u.deleteFailedUI(b.BookID)
			u.jobError("删除失败", err)
			return
		}
		u.applyKindleDeleted(b)
		u.setStatus("已删除 Kindle 文件：%s", b.Title)
		fyne.Do(func() {
			dialog.ShowInformation("删除完成", fmt.Sprintf("已删除《%s》的 Kindle 文件、阅读进度与本地离线副本。", b.Title), u.win)
		})
	case "progress":
		u.indeterminate(fmt.Sprintf("正在同步阅读进度：%s", b.Title))
		plan, err := u.svc.PushKindleProgress(j.ctx, b, true)
		if err != nil {
			u.jobError("进度同步失败", err)
			return
		}
		u.setStatus("《%s》阅读进度已写入并校验：%d%% · 第 %d 章", b.Title, plan.Target.Progress, plan.Target.ChapterIndex+1)
	case "sync-full":
		if done, total, ok := u.batchStartJob(b); ok {
			u.showBatchStep(done, total, b.Title, "正在同步")
		} else {
			u.indeterminate(fmt.Sprintf("正在同步笔记与文件：%s", b.Title))
		}
		res, err := u.svc.SyncBook(j.ctx, b, progress)
		if err != nil {
			u.jobError("同步失败", err)
			return
		}
		extra := ""
		if res.Rebuilt {
			extra = "；已重建 EPUB/AZW3"
		}
		u.applyBookSyncResult(b, res.PublicErr)
		if res.PublicErr != "" {
			u.setStatus("《%s》同步完成，但书友内容拉取失败：%s", b.Title, res.PublicErr)
			return
		}
		u.setStatus("《%s》同步完成：我的 %d 条 · 书友 %d 条；上传成功 %d，跳过 %d，失败 %d%s",
			b.Title, res.MyNotes, res.PublicNotes, res.Uploaded, res.Skipped, res.Failed, extra)
	}
}

// applyKindleDeleted repaints one card as "no local AZW3" as soon as the
// delete job removed the files. Waiting for the catalog scan (or the network
// shelf refresh) would leave the green icon visible and read as a failed
// delete.
func (u *ui) applyKindleDeleted(deleted *model.Book) {
	if deleted == nil {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		u.applyKindleDeletedUI(deleted)
	})
}

// applyKindleDeletedUI must run on the Fyne UI goroutine. It is split from the
// wrapper so an async delete can apply the result inside one fyne.Do without
// scheduling a second, delayed callback.
func (u *ui) applyKindleDeletedUI(deleted *model.Book) {
	if deleted == nil || u.isClosed() {
		return
	}
	if u.deleteSuperseded[deleted.BookID] {
		// A new download/sync was queued while this delete was in flight. Its
		// result owns the card now; do not re-apply the deleted overlay.
		delete(u.deleteSuperseded, deleted.BookID)
		delete(u.deletedIDs, deleted.BookID)
		delete(u.deleteExcluded, deleted.BookID)
		delete(u.deleting, deleted.BookID)
		delete(u.syncWarn, deleted.BookID)
		u.repaintCard(deleted.BookID)
		return
	}
	u.deletedIDs[deleted.BookID] = true
	u.deleteExcluded[deleted.BookID] = true
	delete(u.deleting, deleted.BookID)
	delete(u.syncWarn, deleted.BookID)
	var b *model.Book
	for _, cand := range u.catalog {
		if cand.BookID == deleted.BookID {
			b = cand
			break
		}
	}
	// The grid can outlive the catalog snapshot briefly (or the filtered
	// cards may hold a different book pointer). Fall back to the card's
	// own book so the cover still leaves edit mode and turns gray.
	if b == nil {
		if card := u.cards[deleted.BookID]; card != nil {
			b = card.book
		}
	}
	if b == nil {
		return
	}
	b.Shelf = ""
	b.Staged = ""
	b.LocalAZW3 = false
	b.Stale = false
	b.NotesOutOfSync = false
	if b.EPUBPath != "" {
		b.Status = "待转换"
	} else {
		b.Status = "未下载"
	}
	if card := u.cards[b.BookID]; card != nil {
		// Ensure the card paints from the same updated book pointer.
		card.book = b
		card.refreshCounts()
		// A deleted book is no longer a valid edit-mode target: stop its
		// jiggle and hide the red delete badge immediately.
		card.setEditMode(false)
	}
	if u.selected != nil && u.selected.BookID == b.BookID {
		u.selectBook(b)
	}
	if u.detail != nil && u.detail.visible && u.detail.book != nil && u.detail.book.BookID == b.BookID {
		u.detail.updateChips()
	}
}

// finishJobUI repaints after a worker job. Busy is derived from the queue, so
// a same-book sync still waiting keeps its badge; only a delete's own
// transient marker needs clearing here.
func (u *ui) finishJobUI(id, target string) {
	if id == "" {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		if target == "delete-kindle" {
			delete(u.deleting, id)
		}
		u.repaintCard(id)
	})
}

// applyBookRefreshed clears the per-book update state as soon as its sync or
// rebuild succeeds, so the sync badge disappears without waiting for the
// whole queue (or a full catalog scan).
func (u *ui) applyBookRefreshed(src *model.Book) {
	if src == nil {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		u.applyBookRefreshedUI(src)
	})
}

// applyBookArtifact updates only file artifacts for a kindle download. It
// must not copy the job's enqueue-time note counts over newer sync results.
func (u *ui) applyBookArtifact(src *model.Book) {
	if src == nil {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		b := u.catalogBook(src.BookID)
		if b == nil || u.deletedIDs[b.BookID] {
			return
		}
		applyArtifactFields(b, src)
		u.finishBookStatus(b)
		u.repaintBook(b)
	})
}

func applyArtifactFields(b, src *model.Book) {
	if b == nil || src == nil {
		return
	}
	if src.CacheDir != "" {
		b.EPUBPath, b.CacheDir = src.EPUBPath, src.CacheDir
	}
	if src.Shelf != "" {
		b.Shelf = src.Shelf
	}
	if src.Staged != "" {
		b.Staged = src.Staged
	}
	if src.LocalAZW3 || shelfReady(src.Shelf) || shelfReady(src.Staged) {
		b.LocalAZW3 = true
	}
}

func (u *ui) applyBookRefreshedUI(src *model.Book) {
	b := u.catalogBook(src.BookID)
	if b == nil {
		return
	}
	if u.deletedIDs[b.BookID] {
		// A delete completed while this job was in flight. Do not let the
		// stale job result resurrect its shelf path or sync badge.
		delete(u.syncWarn, b.BookID)
		return
	}
	applyArtifactFields(b, src)
	b.WereadNotes = src.WereadNotes
	b.PublicNotes = src.PublicNotes
	b.LocalNotes = src.WereadNotes
	b.LocalPublicNotes = src.PublicNotes
	b.Stale = false
	b.NotesOutOfSync = false
	delete(u.syncWarn, b.BookID)
	u.finishBookStatus(b)
	u.repaintBook(b)
}

// applyBookSyncResult applies a SyncBook result even when public content was
// only partially available. The private-note side is always current; a public
// failure keeps a warning badge instead of silently showing the old sync dot.
func (u *ui) applyBookSyncResult(src *model.Book, publicErr string) {
	if src == nil {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		b := u.catalogBook(src.BookID)
		if b == nil {
			return
		}
		if u.deletedIDs[b.BookID] {
			delete(u.syncWarn, b.BookID)
			return
		}
		applyArtifactFields(b, src)
		b.WereadNotes = src.WereadNotes
		b.LocalNotes = src.WereadNotes
		if publicErr == "" {
			b.PublicNotes = src.PublicNotes
			b.LocalPublicNotes = src.PublicNotes
			b.Stale = false
			b.NotesOutOfSync = false
			delete(u.syncWarn, b.BookID)
		} else {
			b.NotesOutOfSync = b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
			u.syncWarn[b.BookID] = publicErr
		}
		u.finishBookStatus(b)
		u.repaintBook(b)
	})
}

func (u *ui) catalogBook(id string) *model.Book {
	for _, b := range u.catalog {
		if b.BookID == id {
			return b
		}
	}
	return nil
}

func (u *ui) finishBookStatus(b *model.Book) {
	if b == nil {
		return
	}
	// "有更新" is itself part of needsUpdate. Clear it first so a successful
	// sync can actually leave the update state; the remaining flags/counts
	// decide whether it must come back.
	if b.Status == "有更新" {
		b.Status = ""
	}
	if needsUpdate(b) {
		b.Status = "有更新"
		return
	}
	switch {
	case b.Shelf != "":
		b.Status = "已入书架"
	case b.Staged != "":
		b.Status = "已转换待复制"
	case b.LocalAZW3:
		b.Status = "已入书架"
	case b.EPUBPath != "":
		b.Status = "待转换"
	default:
		b.Status = "未下载"
	}
}

func (u *ui) repaintBook(b *model.Book) {
	if b == nil {
		return
	}
	if card := u.cards[b.BookID]; card != nil {
		card.book = b
		card.refreshCounts()
	}
	if u.selected != nil && u.selected.BookID == b.BookID {
		u.selectBook(b)
	}
	if u.detail != nil && u.detail.visible && u.detail.book != nil && u.detail.book.BookID == b.BookID {
		u.detail.updateChips()
	}
}

func (u *ui) jobError(prefix string, err error) {
	// A cancelled/failed job must not leave a frozen determinate bar under
	// the terminal status.
	fyne.Do(u.hideProgress)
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
			j.cancel()
			if j.target == "delete-kindle" {
				u.cancelDeletePending(b.BookID)
			} else {
				if j.target == "sync-full" {
					if done, total, ok := u.batchCancelJob(b.BookID); ok && total > 0 {
						u.showBatchStep(done, total, "", "已取消一本")
					}
				}
				u.repaintCard(b.BookID)
			}
			u.updateQueueButton()
			u.setStatus("已从下载列表移除：%s（队列剩 %d 项）", b.Title, remaining)
			u.selectBook(b)
			return true
		}
	}
	active := u.active
	u.jobsMu.Unlock()
	if active != nil && active.book.BookID == b.BookID && active.target == target {
		dialog.ShowConfirm("取消任务", fmt.Sprintf("《%s》正在处理，确定取消？", b.Title), func(ok bool) {
			if !ok {
				return
			}
			if !u.requestCancel(active) {
				// The job finished while the confirmation was open. Cancelling
				// its context here would leave a stale "正在取消" status.
				u.setStatus("任务已结束：%s", b.Title)
				u.updateQueueButton()
				return
			}
			u.setStatus("正在取消：%s…", b.Title)
			u.updateQueueButton()
		}, u.win)
		return true
	}
	return false
}

// confirmDeleteKindle is shared by the old Kindle icon path and the cover
// editor's red delete badge. It removes both the device file and the staged
// offline copy after one explicit confirmation.
func (u *ui) confirmDeleteKindle(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if u.deleting[b.BookID] || u.isPending(b.BookID, "delete-kindle") {
		u.setStatus("《%s》已在删除队列中", b.Title)
		return
	}
	dialog.ShowConfirm("删除 Kindle 文件",
		fmt.Sprintf("删除《%s》的 Kindle AZW3（含本地离线副本）及阅读进度/笔记？\n此操作会删除 .sdr 目录。", b.Title),
		func(ok bool) {
			if ok {
				u.deleteNow(b)
			}
		}, u.win)
}

// paintDeletePending immediately switches the target card to the
// not-downloaded look, before any file I/O starts.
func (u *ui) paintDeletePending(b *model.Book) {
	if b == nil {
		return
	}
	b.LocalAZW3 = false
	if card := u.cards[b.BookID]; card != nil {
		card.book = b
		card.refreshCounts()
		card.setEditMode(false)
	}
}

// deleteNow removes the files synchronously so the confirmation has an
// immediate, verifiable result instead of waiting behind a sync/download.
// If the same book is actively downloading/converting, fall back to the
// serialized queue; everything else is cancelled for this book first.
func (u *ui) deleteNow(b *model.Book) {
	if b == nil {
		return
	}
	if u.deleting[b.BookID] {
		u.setStatus("《%s》正在删除中", b.Title)
		return
	}
	u.selectBook(b)
	u.deletedIDs[b.BookID] = true
	u.deleteExcluded[b.BookID] = true
	u.deleteSuperseded[b.BookID] = false
	u.deleting[b.BookID] = true
	hadLocal := b.LocalAZW3
	u.paintDeletePending(b)
	// Invalidate any catalog scan that started before the delete. It can still
	// carry the old Shelf path and would otherwise resurrect the green cover.
	u.catalogGen.Add(1)
	// The invalidated refresh callback returns without its normal busy cleanup.
	u.hideProgress()
	u.setBusy(false)
	u.jobsMu.Lock()
	activeSame := u.active != nil && u.active.book != nil && u.active.book.BookID == b.BookID
	var kept []*job
	for _, j := range u.queued {
		if j.book != nil && j.book.BookID == b.BookID {
			j.cancel()
			if j.target == "sync-full" {
				u.batchCancelJob(b.BookID)
			}
			continue
		}
		kept = append(kept, j)
	}
	u.queued = kept
	u.jobsMu.Unlock()
	u.repaintCard(b.BookID)
	u.updateQueueButton()
	if activeSame {
		// The worker owns these files right now. Cancel it, queue the delete,
		// and keep the already-painted pending state. The paint above is what
		// makes the cover change before the worker can reach the delete.
		u.enqueue(b, "delete-kindle", "正在删除 Kindle 文件…")
		return
	}
	// Never run filesystem I/O in the dialog callback: that callback is on the
	// Fyne UI goroutine, so a slow .sdr/state removal freezes the repaint the
	// user is waiting for. Paint first, then delete in the background. Work on
	// a copy: DeleteKindle mutates Shelf/Staged, and those fields are read by
	// the UI goroutine during repaints.
	work := *b
	u.setStatus("正在删除 Kindle 文件：%s", b.Title)
	u.deleteWG.Add(1)
	u.deleteFileWG.Add(1)
	go u.runDelete(&work, hadLocal)
}

func (u *ui) runDelete(b *model.Book, hadLocal bool) {
	defer u.deleteWG.Done()
	err := u.svc.DeleteKindle(b)
	u.deleteFileWG.Done()
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		if err != nil {
			delete(u.deletedIDs, b.BookID)
			delete(u.deleteExcluded, b.BookID)
			delete(u.deleting, b.BookID)
			if u.deleteSuperseded[b.BookID] {
				delete(u.deleteSuperseded, b.BookID)
				u.repaintCard(b.BookID)
				return
			}
			if ub := u.catalogBook(b.BookID); ub != nil {
				ub.LocalAZW3 = hadLocal
				if card := u.cards[ub.BookID]; card != nil {
					card.book = ub
					card.refreshCounts()
					card.setEditMode(u.editMode)
				}
			}
			u.setStatus("删除失败：%s", err)
			dialog.ShowError(fmt.Errorf("删除《%s》失败：%w", b.Title, err), u.win)
			return
		}
		u.applyKindleDeletedUI(b)
		u.setStatus("已删除 Kindle 文件：%s", b.Title)
		dialog.ShowInformation("删除完成", fmt.Sprintf("已删除《%s》的 Kindle 文件、阅读进度与本地离线副本。", b.Title), u.win)
	})
}

// deleteFailedUI clears the optimistic overlay after a worker-side delete
// error. The following local catalog scan will read the real file state.
func (u *ui) deleteFailedUI(id string) {
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		delete(u.deletedIDs, id)
		delete(u.deleteExcluded, id)
		delete(u.deleting, id)
		delete(u.deleteSuperseded, id)
		if card := u.cards[id]; card != nil {
			card.applyCoverState()
		}
	})
}

func (u *ui) toggleKindle(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if u.deleting[b.BookID] {
		u.setStatus("《%s》正在删除中，请稍候", b.Title)
		return
	}
	// A file that is actually on the Kindle always owns the green icon, so a
	// click must ask to delete before anything else. This includes stale
	// books: updates go through the red dot / note sync, while this icon must
	// never silently turn into a re-push. Stat the shelf path so an unplugged
	// Kindle (stale catalog snapshot) falls through instead of deleting a
	// vanished mount. A scheduled delete is not queued twice.
	if u.isPending(b.BookID, "delete-kindle") {
		u.setStatus("《%s》已在删除队列中", b.Title)
		return
	}
	if b.Shelf != "" && shelfReady(b.Shelf) {
		u.confirmDeleteKindle(b)
		return
	}
	if u.toggleJob(b, "kindle") {
		return
	}
	if u.svc.RootPath() == "" {
		u.enqueue(b, "kindle", "Kindle 未连接，先下载并转换为 AZW3…")
		return
	}
	u.enqueue(b, "kindle", "正在转换并推送到 Kindle…")
}

func (u *ui) forceUpdate(b *model.Book) {
	if b == nil {
		return
	}
	u.selectBook(b)
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "同步笔记需要先扫码登录。", u.win)
		return
	}
	if u.isPending(b.BookID, "sync-full") || u.isPending(b.BookID, "force-update") {
		if u.promoteJob(b.BookID, "sync-full") || u.promoteJob(b.BookID, "force-update") {
			u.setStatus("已优先处理本书：《%s》", b.Title)
		} else {
			u.setStatus("本书正在同步中：《%s》", b.Title)
		}
		return
	}
	if b.NotesOutOfSync {
		dialog.ShowConfirm("同步笔记并重建",
			fmt.Sprintf("将拉取《%s》的云端笔记并重建主书。\n若本地有云端没有的笔记，也会上传到微信读书。继续？", b.Title),
			func(ok bool) {
				if ok {
					u.enqueueFront(b, "sync-full", "正在同步本书笔记并重建注释书…")
				}
			}, u.win)
		return
	}
	u.enqueueFront(b, "force-update", "正在强制更新 EPUB/AZW3…")
}

func (u *ui) syncSelectedNotes() {
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "请先扫码登录，再同步笔记。", u.win)
		u.showLogin()
		return
	}
	plans := syncQueue(u.catalog)
	if len(plans) == 0 {
		u.setStatus("所有书的笔记和文件都已同步")
		return
	}
	var names []string
	for i, p := range plans {
		if i == 5 {
			names = append(names, fmt.Sprintf("等 %d 本", len(plans)))
			break
		}
		names = append(names, fmt.Sprintf("《%s》%s", p.book.Title, p.direction))
	}
	msg := fmt.Sprintf("按最短预计耗时排队同步 %d 本书：\n%s\n\n公开书友内容只下载；我的笔记只上传云端没有的部分。",
		len(plans), strings.Join(names, "、"))
	dialog.ShowConfirm("笔记同步", msg, func(ok bool) {
		if !ok {
			return
		}
		u.startSyncBatch(plans)
		u.showBatchStep(0, len(plans), "", "准备同步")
		for _, p := range plans {
			u.enqueue(p.book, "sync-full", "正在排队同步："+p.book.Title)
		}
	}, u.win)
}

// enterEditMode starts the iOS-style cover editor: every cover jiggles and
// local books expose a delete badge. It is intentionally mouse/gesture based;
// the 完成 button and Escape exit it.
func (u *ui) enterEditMode() {
	if u.editMode {
		return
	}
	u.editMode = true
	if u.detail != nil && u.detail.visible {
		u.detail.hide()
	}
	if u.detailBtn != nil {
		u.detailBtn.Disable()
	}
	if u.progressBtn != nil {
		u.progressBtn.Disable()
	}
	if u.editDoneBtn != nil {
		u.editDoneBtn.Show()
	}
	u.setHint("编辑模式：点封面右上角 − 删除；完成后点“完成”")
	for _, card := range u.cards {
		card.setEditMode(true)
	}
	stop := make(chan struct{})
	u.editStop = stop
	go func() {
		ticker := time.NewTicker(45 * time.Millisecond)
		defer ticker.Stop()
		phase := 0.0
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				phase += 0.55
				dx := float32(math.Sin(phase)) * 1.6
				fyne.Do(func() {
					if !u.editMode {
						return
					}
					for _, card := range u.cards {
						card.setJiggle(dx)
					}
				})
			}
		}
	}()
}

func (u *ui) exitEditMode() {
	if !u.editMode {
		return
	}
	u.editMode = false
	u.deleteExcluded = map[string]bool{}
	if u.editStop != nil {
		close(u.editStop)
		u.editStop = nil
	}
	for _, card := range u.cards {
		card.setEditMode(false)
	}
	if u.editDoneBtn != nil {
		u.editDoneBtn.Hide()
	}
	if u.selected != nil {
		u.selectBook(u.selected)
	} else {
		u.showEmptyDetail()
	}
	u.setHint("单击封面查看详情")
}

func (u *ui) pushSelectedProgress() {
	b := u.selected
	if b == nil {
		return
	}
	if !u.svc.HasSession() {
		dialog.ShowInformation("微信读书未登录", "同步阅读进度需要先扫码登录。", u.win)
		u.showLogin()
		return
	}
	if u.isPending(b.BookID, "progress") {
		return
	}
	// Guard the plan read itself: isPending only covers queued jobs, so a
	// second click while the first reader request is in flight would open a
	// second confirmation and could enqueue a duplicate write.
	u.jobsMu.Lock()
	if u.progressPlanning == b.BookID {
		u.jobsMu.Unlock()
		return
	}
	u.progressPlanning = b.BookID
	u.jobsMu.Unlock()
	u.setStatus("正在读取 Kindle 阅读位置…")
	go func() {
		plan, err := u.svc.KindleProgressPlan(context.Background(), b)
		fyne.Do(func() {
			u.jobsMu.Lock()
			if u.progressPlanning == b.BookID {
				u.progressPlanning = ""
			}
			u.jobsMu.Unlock()
			if err != nil {
				u.setStatus("读取阅读进度失败: %s", err)
				dialog.ShowError(err, u.win)
				return
			}
			// The read can take a while; do not pop a confirmation for a book
			// the user has since deselected (or a window that is closing).
			u.jobsMu.Lock()
			closed := u.closed
			u.jobsMu.Unlock()
			if closed || u.selected == nil || u.selected.BookID != b.BookID {
				u.setStatus("阅读进度读取完成；当前选中书目已变化，未弹出确认")
				return
			}
			current := "未找到云端进度"
			if plan.Current != nil {
				current = fmt.Sprintf("%d%%（第 %d 章，偏移 %d）",
					plan.Current.Progress, plan.Current.ChapterIndex+1, plan.Current.ChapterOffset)
				if plan.Current.ChapterUID == plan.Target.ChapterUID &&
					absDiff(plan.Current.ChapterOffset-plan.Target.ChapterOffset) <= 1 &&
					absDiff(plan.Current.Progress-plan.Target.Progress) <= 1 {
					u.setStatus("微信读书进度已是该位置，无需写入")
					dialog.ShowInformation("进度已同步", "微信读书云端进度已与 Kindle 当前位置一致。", u.win)
					return
				}
			}
			warning := ""
			if plan.Current != nil && plan.Target.Progress < plan.Current.Progress {
				warning = "\n注意：微信读书可能保留更高的历史进度百分比，只更新当前章节位置。"
			}
			msg := fmt.Sprintf("《%s》\n\nKindle 位置 %d → 第 %d 章《%s》，偏移 %d，约 %d%%\n微信读书云端当前：%s\n\n将覆盖微信读书云端阅读位置。写入后回读不一致会停止，不会重试。%s继续？",
				b.Title, plan.Mapped.KindlePosition, plan.Mapped.ChapterIndex+1, plan.Mapped.ChapterTitle,
				plan.Mapped.ChapterOffset, plan.Mapped.Progress, current, warning)
			u.setStatus("Kindle 阅读位置：约 %d%% · 第 %d 章；等待确认",
				plan.Mapped.Progress, plan.Mapped.ChapterIndex+1)
			body := widget.NewLabel(msg)
			body.Wrapping = fyne.TextWrapWord
			confirm := widget.NewCheck("我确认覆盖微信读书云端阅读位置", nil)
			content := container.NewVBox(body, widget.NewSeparator(), confirm)
			dialog.ShowCustomConfirm("同步阅读进度到微信读书", "写入", "取消", content, func(ok bool) {
				if !ok {
					return
				}
				if !confirm.Checked {
					dialog.ShowInformation("需要确认", "请先勾选“我确认覆盖微信读书云端阅读位置”。", u.win)
					return
				}
				if u.isPending(b.BookID, "progress") {
					return
				}
				u.enqueue(b, "progress", "正在同步阅读进度…")
			}, u.win)
		})
	}()
}

func absDiff(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type syncDirection string

const (
	syncDownload syncDirection = "下载"
	syncUpload   syncDirection = "上传"
	syncBoth     syncDirection = "双向"
)

type syncPlan struct {
	book      *model.Book
	direction syncDirection
	cost      int
}

// planSync decides whether a book needs cloud-to-local download, local-to-cloud
// upload, or both. Public notes only support download.
func planSync(b *model.Book) (syncPlan, bool) {
	if b == nil {
		return syncPlan{}, false
	}
	// Sync exactly the books the user can see as needing refresh: a local
	// AZW3 plus the cover sync badge (`needsUpdate`). A leftover EPUB cache,
	// a pure upload backlog without a badge, or an unchanged book must not
	// enter the queue.
	if !b.LocalAZW3 || !needsUpdate(b) {
		return syncPlan{}, false
	}
	download := b.Stale || b.NotesOutOfSync || b.PublicNotes != b.LocalPublicNotes ||
		b.WereadNotes > b.LocalNotes
	upload := b.WereadNotes < b.LocalNotes || len(b.NewNotes) > 0
	dir := syncDirection("")
	switch {
	case download && upload:
		dir = syncBoth
	case download:
		dir = syncDownload
	case upload:
		dir = syncUpload
	default:
		return syncPlan{}, false
	}
	cost := 1
	if download {
		cost = 2
		if b.Stale {
			cost = 3
		}
	}
	return syncPlan{book: b, direction: dir, cost: cost}, true
}

// syncQueue orders books by shortest expected work first, so a time-limited
// run completes as many books as possible: upload-only before bidirectional,
// and downloads that need a rebuild last. Ties use the smaller note count.
func syncQueue(books []*model.Book) []syncPlan {
	var plans []syncPlan
	for _, b := range books {
		if p, ok := planSync(b); ok {
			plans = append(plans, p)
		}
	}
	sort.SliceStable(plans, func(i, j int) bool {
		if plans[i].cost != plans[j].cost {
			return plans[i].cost < plans[j].cost
		}
		ni := plans[i].book.WereadNotes + plans[i].book.PublicNotes
		nj := plans[j].book.WereadNotes + plans[j].book.PublicNotes
		if ni != nj {
			return ni < nj
		}
		return plans[i].book.Title < plans[j].book.Title
	})
	return plans
}

func (u *ui) setAvatar(img image.Image) {
	for _, a := range []*avatarButton{u.avatar, u.customAvatar} {
		if a == nil {
			continue
		}
		if img == nil {
			a.Reset()
		} else {
			a.SetImage(img)
		}
	}
}

func (u *ui) loadAvatar() {
	if !u.svc.HasSession() {
		u.setAvatar(nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		profile, err := u.svc.Profile(ctx)
		if err != nil {
			return
		}
		var img image.Image
		if profile.Avatar != "" {
			if data, err := u.svc.Avatar(ctx, profile.Avatar); err == nil {
				img, _, _ = image.Decode(bytes.NewReader(data))
			}
		}
		fyne.Do(func() {
			if !u.svc.HasSession() {
				return
			}
			u.profileName = profile.Name
			u.setAvatar(img)
		})
	}()
}

func (u *ui) showAccountMenu() {
	if !u.svc.HasSession() {
		u.showLogin()
		return
	}
	name := u.profileName
	if name == "" {
		name = "微信读书账户"
	}
	label := widget.NewLabel("当前账号：" + name)
	label.Wrapping = fyne.TextWrapWord
	var dlg *dialog.CustomDialog
	refresh := widget.NewButtonWithIcon("刷新登录", theme.LoginIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
		u.showLogin()
	})
	logout := widget.NewButtonWithIcon("登出", theme.LogoutIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
		dialog.ShowConfirm("登出", "确定退出当前微信读书账号？\n退出后下次启动不会自动登录。", func(ok bool) {
			if !ok {
				return
			}
			if err := u.svc.Logout(); err != nil {
				dialog.ShowError(err, u.win)
				return
			}
			u.profileName = ""
			u.setAvatar(nil)
			u.updateLoginChip()
			u.showLogin()
		}, u.win)
	})
	logout.Importance = widget.DangerImportance
	actions := container.NewGridWithColumns(2, refresh, logout)
	content := container.NewVBox(label, widget.NewSeparator(), actions)
	dlg = dialog.NewCustom("微信读书账户", "关闭", content, u.win)
	dlg.Resize(fyne.NewSize(380, 230))
	dlg.Show()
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
	if tip := u.tooltipManager(); tip != nil {
		// The catalog is covered, so any visible card tooltip must go with it.
		tip.Hide()
	}
	if u.detail != nil {
		u.detail.hide()
	}
	if u.detailBtn != nil {
		u.detailBtn.Disable()
	}
	u.setLoginChip("微信读书 登录中", chipBusy)
	if u.win != nil && u.win.Canvas() != nil {
		u.win.Canvas().Unfocus()
	}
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
				// Clear loginActive and show the retry affordance; a
				// status-only error would leave retry unable to start.
				u.loginFailed(err.Error())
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
	last := ""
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
			// A refreshed QR can have the same line count; compare content.
			key := strings.Join(lines, "\n")
			if key != "" && key != last {
				last = key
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
						// Keep the chip on "登录中" until ReloadSession loads the
						// new credentials; on a first login HasSession is still
						// false here, so an early updateLoginChip would flash
						// "未登录".
						u.setStatus("登录成功，正在读取微信读书书架…")
					})
					go func() {
						u.svc.ReloadSession()
						fyne.Do(func() {
							u.updateLoginChip()
							if u.svc.HasSession() {
								u.loadAvatar()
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
	api := weread.APIDisabled(detail)
	msg := strings.TrimSpace(detail)
	if msg == "" {
		msg = "微信读书登录返回非零退出码"
	}
	fyne.Do(func() {
		// loginFailed is called from the polling goroutine as well; all
		// widget mutation belongs on the Fyne main thread.
		if u.svc.HasSession() {
			// A refresh-login attempt failed but the old session is still
			// valid: return to the shelf instead of trapping the user behind
			// a full-screen QR overlay.
			u.loginOverlay.Hide()
			u.catalogView.Show()
			if u.detailBtn != nil {
				u.detailBtn.Enable()
			}
			u.updateLoginChip()
			u.setStatus("重新登录失败，仍使用原登录态：%s", msg)
			if api {
				dialog.ShowInformation("微信读书 API 未开启", weread.APIHelp, u.win)
			}
			return
		}
		u.setLoginChip("微信读书 未登录", chipOff)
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
			// Connection is already visible in the status bar and the Kindle
			// icon; do not pop a dialog with the mount path.
			u.setStatus("已连接 Kindle：%s", root)
			u.refreshCatalog(true)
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
		fyne.Do(func() {
			tone := statusTone(chipBusy, u.dark)
			u.kindleChip.SetStatus("Kindle 连接中…", tone, chipBusy)
			if u.customKindle != nil {
				// The X11 custom titlebar replaces the legacy toolbar, so the
				// connecting state must be mirrored there or Linux users never
				// see that a mount attempt is in progress.
				u.customKindle.SetStatus("Kindle 连接中…", tone, chipBusy)
			}
		})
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
					tone := statusTone(chipError, u.dark)
					u.kindleChip.SetStatus("Kindle 挂载失败", tone, chipError)
					if u.customKindle != nil {
						u.customKindle.SetStatus("Kindle 挂载失败", tone, chipError)
					}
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

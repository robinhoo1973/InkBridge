// Package gui is the Fyne desktop front end: a cover grid, a detail pane,
// QR login, USB polling, a serial job queue, and download/cancel toggles.
package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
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
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
)

// Run starts the desktop application and blocks until the window closes.
func Run(opts service.Options) int {
	return run(opts, nil, nil)
}

// run is the shared production startup path. attach/started are nil for the
// shipped binary; e2e-only builds may attach a read-only observer after the UI
// exists and mark when the Fyne lifecycle has started.
func run(opts service.Options, attach func(*ui), started func()) int {
	setupWindowsAppID()
	// GLFW derives the X11 WM_CLASS instance name from RESOURCE_NAME. Without
	// it the class is the window title, so the desktop entry's
	// StartupWMClass=inkbridge would not group the window or its icon.
	if runtime.GOOS == "linux" && os.Getenv("RESOURCE_NAME") == "" {
		_ = os.Setenv("RESOURCE_NAME", "inkbridge")
	}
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
	// If shutdown timed out, a worker may still be writing; closing the
	// service underneath it would corrupt state. The process exit reclaims
	// the handles instead.
	var shutdownTimedOut *atomic.Bool
	defer func() {
		if shutdownTimedOut != nil && shutdownTimedOut.Load() {
			return
		}
		done := make(chan struct{})
		go func() { svc.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			fmt.Fprintln(os.Stderr, "服务关闭超时，直接退出")
		}
	}()

	prepareLinuxTitlebar()
	a := fyneapp.NewWithID("com.robinhoo.inkbridge")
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
	if winIcon := windowIcon(); winIcon != nil {
		win.SetIcon(winIcon)
	}
	ui := newUI(a, win, svc)
	// Fyne handles SIGINT/SIGTERM by calling Quit directly (not requestQuit),
	// so without this defer the service below was closed while workers could
	// still be writing. The Once makes the normal tray-quit path a no-op and
	// lets shutdownTimedOut suppress svc.Close if a worker is wedged.
	defer ui.shutdownOnce.Do(ui.shutdown)
	shutdownTimedOut = &ui.shutdownTimedOut
	ui.dark = dark
	ui.applyTheme()
	win.SetContent(ui.root)
	win.Resize(fyne.NewSize(1180, 760))
	win.CenterOnScreen()
	win.SetCloseIntercept(ui.handleClose)
	ui.start()
	if attach != nil {
		attach(ui)
	}
	// Fyne only starts the systray loop if SetSystemTrayMenu ran before
	// ShowAndRun checks for it. Registering from OnStarted is too late: the
	// macOS status item is never created and close-to-tray hides the window
	// with no way to restore it. SetSystemTrayWindow replaces the close
	// intercept with Hide, so install our guarded handler again right after.
	ui.setupTray()
	win.SetCloseIntercept(ui.handleClose)
	a.Lifecycle().SetOnStarted(func() {
		if started != nil {
			started()
		}
		// The hidden infinite progress bar starts animating as soon as the
		// stack layout creates its renderer; stop it until a job needs it.
		ui.progressInf.Stop()
		applyWindowsTitleBar(win.Title(), ui.dark)
		ui.tryCustomTitlebar()
		ui.guideStartTimer = time.AfterFunc(1200*time.Millisecond, func() {
			fyne.Do(func() {
				if ui.isClosed() {
					return
				}
				ui.guideArmed.Store(true)
				ui.maybeStartGuide()
			})
		})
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
	// failed is set by the worker path before it returns a terminal error.
	// workerLoop uses it to avoid counting a failed batch item as completed.
	failed bool
}

type ui struct {
	app fyne.App
	win fyne.Window
	svc *service.App

	root              fyne.CanvasObject
	grid              *fyne.Container
	gridLayout        *coverGridLayout
	catalogScroll     *container.Scroll
	catalogScrollView *resizeObserver
	catalogView       fyne.CanvasObject
	empty             fyne.CanvasObject
	emptyLabel        *widget.Label
	cards             map[string]*bookCard
	allCards          map[string]*bookCard
	freeCards         []*bookCard
	placeholderPool   []fyne.CanvasObject
	gridBooks         []*model.Book
	virtualGrid       bool
	catalog           []*model.Book
	selected          *model.Book
	catalogGen        atomic.Int64
	// refreshing coalesces catalog scans. Login completion, USB attach and
	// queue drain can all request a refresh within the same second; letting
	// them overlap made two Catalog/Normalize passes race on *.part files.
	refreshing     atomic.Bool
	catalogScanned atomic.Bool
	// refreshPending records a refresh refused while another scan was in
	// flight, so it can be retried instead of silently dropped.
	refreshPending       atomic.Bool
	refreshPendingRemote atomic.Bool
	// localProgressRunning coalesces the background pass that maps each
	// book's Kindle sidecar position. The mapping reads the AZW3 text and is
	// too heavy for Catalog or the UI thread.
	localProgressRunning atomic.Bool
	// localProgressPending is the newest generation that asked for a pass
	// while one was already running.
	localProgressPending atomic.Int64
	// notesSeq advances after a successful note sync. The open detail sheet
	// uses it to reload same-count note edits that the count-only comparison
	// below cannot detect.
	notesSeq atomic.Int64
	// catalogMu serializes Catalog/Normalize file scans. A full remote scan
	// and the queue worker's local scan can otherwise touch the same *.part
	// or cover cache concurrently.
	catalogMu sync.Mutex
	catalogWG sync.WaitGroup
	workerWG  sync.WaitGroup
	browserWG sync.WaitGroup
	// shutdownTimedOut prevents Run's deferred svc.Close from racing a worker
	// that outlived the bounded shutdown wait.
	shutdownTimedOut atomic.Bool

	loginChip       *chip
	kindleChip      *chip
	cloudChip       *chip
	customLogin     *chip
	customKindle    *chip
	customCloud     *chip
	avatar          *avatarButton
	customAvatar    *avatarButton
	profileName     string
	accountLogout   *widget.Button
	legacyTop       fyne.CanvasObject
	chromeTop       *fyne.Container
	chromeBottom    *fyne.Container
	customTitle     fyne.CanvasObject
	titleHost       *fyne.Container
	customBarBg     *canvas.Rectangle
	minBtn          *widget.Button
	maxBtn          *widget.Button
	closeBtn        *widget.Button
	maximized       bool
	windowHidden    atomic.Bool
	resizeOverlay   *fyne.Container
	search          *widget.Entry
	searchTimer     *time.Timer
	status          *widget.Label
	healthBtn       *actionButton
	health          storageHealth
	healthKey       string
	healthChecking  atomic.Bool
	healthNextProbe atomic.Int64
	progress        *widget.ProgressBar
	progressInf     *widget.ProgressBarInfinite
	progressHost    *fyne.Container
	detailBar       *widget.Label
	bodyBg          *canvas.Rectangle
	statusBg        *canvas.Rectangle
	notesBtn        *actionButton
	refreshBtn      *actionButton
	detailBtn       *actionButton
	progressBtn     *actionButton
	queueBtn        *actionButton
	statusActions   *fyne.Container
	hint            *widget.Label
	guideBtn        *actionButton
	guide           *guideLayer
	guideArmed      atomic.Bool
	guideForceStart atomic.Bool
	guideCoverWait  atomic.Bool
	guideStartTimer *time.Timer
	// hoverCard is the single card currently allowed to paint the hover
	// shadow. Fyne can miss MouseOut when a virtualized card is swapped out,
	// so entering another card explicitly clears the previous one.
	hoverCard *bookCard

	detail    *detailPanel
	workspace *fyne.Container

	loginOverlay fyne.CanvasObject
	loginBg      *canvas.Rectangle
	authCleanup  func()
	loginQR      *canvas.Image
	loginStatus  *widget.Label
	loginRetry   *widget.Button
	loginHelp    *widget.Label
	loginActive  bool
	accountVID   string

	// deletedIDs is an authoritative UI overlay for books whose Kindle files
	// were deleted. Catalog scans may still carry a stale Shelf path while a
	// refresh is in flight; projecting this map keeps the card in "not
	// downloaded" mode until the user explicitly downloads it again.
	deletedIDs       map[string]bool
	deleting         map[string]bool
	deleteSuperseded map[string]bool
	dedupPrompted    map[string]bool
	// syncWarn is the only stored sync-badge state. Busy is derived from the
	// active/queued jobs so cancelling or finishing a job cannot leave an
	// ellipsis stuck on the cover.
	syncWarn map[string]string
	// Batch sync progress: the bottom bar shows current book and completed/
	// total count while chapter progress stays available inside the fraction.
	batchMu         sync.Mutex
	batchActive     bool
	batchTotal      int
	batchInitial    int
	batchDone       int
	batchIDs        map[string]bool
	batchTitle      string
	batchSummary    bool
	batchBooksOK    int
	batchBookFails  int
	batchUploaded   int
	batchSkipped    int
	batchFailed     int
	batchPublicWarn int

	coverSem     chan struct{}
	coverMu      sync.Mutex
	coverCache   map[string]image.Image
	coverPending map[string][]func(image.Image)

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
	// Phase progress covers job stages with no per-chapter counter (AZW3
	// conversion, Kindle copy). fraction is the job-wide completion in [0,1]
	// and phaseLabel is a complete, already-localized status fragment.
	progressPhase      bool
	progressFraction   float64
	progressPhaseLabel string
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
	// cloudAuthOpen prevents a second Amazon flow from replacing the PKCE
	// verifier while the first browser session is still waiting.
	cloudAuthMu   sync.Mutex
	cloudAuthOpen bool
	mounting      bool
	mountWarn     bool
	mountRetry    time.Time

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
		cards: map[string]*bookCard{}, allCards: map[string]*bookCard{}, coverSem: make(chan struct{}, 4),
		coverCache: map[string]image.Image{}, coverPending: map[string][]func(image.Image){}, dark: true,
		deletedIDs:       map[string]bool{},
		deleting:         map[string]bool{},
		deleteSuperseded: map[string]bool{},
		dedupPrompted:    map[string]bool{},
		syncWarn:         map[string]string{},
		batchIDs:         map[string]bool{},
		progressSignal:   make(chan struct{}, 1),
		progressStop:     make(chan struct{}),
	}
	u.accountVID = svc.AccountVID()
	u.build()
	return u
}

func (u *ui) build() {
	u.loginChip = newChip("weread", "微信读书 未登录", hex("#6b7280"), nil)
	u.loginChip.Reserve("微信读书 未登录")
	u.kindleChip = newChip("kindledevice", "Kindle USB 未连接", hex("#6b7280"), nil)
	u.kindleChip.Reserve("Kindle 挂载失败")
	u.cloudChip = newChip("kindlecloud", "Kindle 云端 未授权", hex("#38bdf8"), nil)
	u.cloudChip.Reserve("Kindle 云端 未选择设备")
	title := widget.NewLabelWithStyle("Kindle × 微信读书 同步工具", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.search = widget.NewEntry()
	u.search.SetPlaceHolder("书名或作者")
	u.search.OnChanged = func(string) {
		if u.searchTimer != nil {
			u.searchTimer.Stop()
		}
		u.searchTimer = time.AfterFunc(180*time.Millisecond, func() {
			fyne.Do(func() {
				if !u.isClosed() {
					u.renderCatalog()
				}
			})
		})
	}
	u.refreshBtn = newActionButton("刷新", theme.ViewRefreshIcon(), func() { u.refreshCatalog(true) })
	u.notesBtn = newActionButton("笔记同步", theme.DocumentIcon(), u.syncSelectedNotes)
	u.avatar = newAvatarButton(u.showAccountMenu)
	u.hint = widget.NewLabel("单击封面查看详情")
	u.hint.SizeName = theme.SizeNameCaptionText
	u.hint.Importance = widget.MediumImportance
	// A fixed cell keeps a long hover hint from driving the window's minimum
	// width (Fyne grows the window to the toolbar's MinSize).
	u.hint.Truncation = fyne.TextTruncateEllipsis
	u.guideBtn = newActionButton("使用引导", theme.HelpIcon(), func() { u.startGuide(true) })
	u.guideBtn.Importance = widget.LowImportance
	u.initStorageHealth()
	toolbar := container.NewHBox(u.notesBtn, u.refreshBtn, u.guideBtn, u.healthBtn, layout.NewSpacer(),
		widget.NewLabel("搜索"), container.NewGridWrap(fyne.NewSize(220, 36), u.search))
	icon := canvas.NewImageFromResource(appIcon())
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(24, 24))
	topLeft := container.NewHBox(icon, title)
	// The WeRead chip is the account avatar: bright when connected, gray
	// mask when not. It replaces the separate avatar button in the titlebar.
	topRight := container.NewHBox(u.loginChip, u.cloudChip, u.kindleChip)
	u.legacyTop = container.NewBorder(nil, nil, topLeft, topRight)
	u.customTitle = u.buildCustomTitlebar()
	u.titleHost = container.NewStack(u.legacyTop)
	// Clicking the avatar opens the account menu (or the login screen when
	// logged out), so account switching stays available from the same icon.
	u.loginChip.onTap = u.showAccountMenu
	if u.customLogin != nil {
		u.customLogin.onTap = u.showAccountMenu
	}
	if u.cloudChip != nil {
		u.cloudChip.onTap = u.showCloudSettings
	}
	if u.customCloud != nil {
		u.customCloud.onTap = u.showCloudSettings
	}
	if u.kindleChip != nil {
		u.kindleChip.onTap = u.showUSBInfo
	}
	if u.customKindle != nil {
		u.customKindle.onTap = u.showUSBInfo
	}

	// The legacy container tree measures ~263px tall; keep its escape hatch on
	// the original cell height instead of clipping it into the compact cell.
	gridHeight := cardMinHeight
	if legacyCardTree {
		gridHeight = 264
	}
	u.gridLayout = &coverGridLayout{minWidth: cardMinWidth, height: gridHeight, gap: cardGridGap}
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
	u.catalogScroll.OnScrolled = func(fyne.Position) { u.applyGridWindow() }
	// Re-window the virtual grid when the viewport changes size, not only when
	// the scroll offset moves (Fyne fires OnScrolled only on offset changes).
	u.catalogScrollView = newResizeObserver(u.catalogScroll, u.applyGridWindow)
	u.catalogView = container.NewStack(container.NewPadded(container.NewBorder(
		nil, nil, sidePad(12), sidePad(12), u.catalogScrollView,
	)), u.empty)

	u.detailBar = widget.NewLabel("")
	u.detailBar.Truncation = fyne.TextTruncateEllipsis
	u.detailBar.SizeName = theme.SizeNameCaptionText
	u.detailBtn = newActionButton("查看详情", theme.NavigateNextIcon(), u.showSelectedDetail)
	u.detailBtn.Importance = widget.LowImportance
	u.detailBtn.Disable()
	u.progressBtn = newActionButton("同步进度", theme.UploadIcon(), u.pushSelectedProgress)
	u.progressBtn.Importance = widget.LowImportance
	u.progressBtn.Disable()
	u.queueBtn = newActionButton("下载队列", theme.ListIcon(), u.showQueueDialog)
	u.queueBtn.Importance = widget.LowImportance
	u.queueBtn.Disable()
	u.status = widget.NewLabel("准备中…")
	u.status.Truncation = fyne.TextTruncateEllipsis
	u.status.SizeName = theme.SizeNameCaptionText
	u.progress = widget.NewProgressBar()
	u.progress.Hide()
	u.progressInf = widget.NewProgressBarInfinite()
	u.progressInf.Hide()
	u.progressHost = container.NewStack(u.progress)
	progressBox := container.NewGridWrap(fyne.NewSize(190, 24), u.progressHost)
	// The status bar owns transient hover hints, operation state, library
	// counts and the job progress bar. Keeping them here stops the toolbar
	// from reserving a permanent 340px hint cell beside the search field.
	statusHint := container.NewGridWrap(fyne.NewSize(340, 30), u.hint)
	// Status owns the flexible center of the footer instead of a fixed 260px
	// cell: operation errors such as "账本待修复，请勿重复发送" were ellipsized
	// before their actionable half. The label's ellipsis keeps MinSize small.
	statusBox := container.NewStack(u.status, newDoubleTapArea(u.showQueueDialog))
	statusRow := container.NewBorder(nil, nil, statusHint,
		container.NewHBox(vCenter(progressBox), newResizeSurface(u, 4)), statusBox)
	u.statusActions = container.NewHBox(u.queueBtn, u.progressBtn, u.detailBtn)
	detailRow := container.NewBorder(nil, nil, nil, u.statusActions, u.detailBar)
	paddedDetailRow := container.New(layout.NewCustomPaddedLayout(6, 4, 16, 16), detailRow)
	paddedStatusRow := container.New(layout.NewCustomPaddedLayout(4, 8, 16, 16), statusRow)
	u.statusBg = canvas.NewRectangle(hex("#0f172a"))
	statusBar := container.NewStack(u.statusBg, paddedStatusRow)
	bottom := container.NewVBox(widget.NewSeparator(), paddedDetailRow, statusBar)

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
	// The QR overlay owns the workspace until login succeeds or fails; without
	// a cancel affordance a mis-click stranded the user behind the QR for up
	// to the 180s poll timeout.
	loginCancel := widget.NewButton("取消登录", func() { u.cancelLogin() })
	loginCancel.Importance = widget.LowImportance
	loginContent := container.NewCenter(container.NewVBox(
		u.loginStatus,
		container.NewCenter(u.loginQR),
		u.loginRetry,
		u.loginHelp,
		hint,
		loginCancel,
	))
	u.loginOverlay = container.NewStack(u.loginBg, loginContent)
	u.loginOverlay.Hide()
	body := container.NewStack(u.bodyBg, u.catalogView, u.loginOverlay)
	u.buildDetailPanel()

	u.updateDeviceChip()
	u.updateCloudChip()
	u.applyTheme()
	u.resizeOverlay = newResizeOverlay(u)
	u.resizeOverlay.Hide()
	paddedToolbar := container.New(layout.NewCustomPaddedLayout(8, 8, 16, 16), toolbar)
	u.chromeTop = paddedToolbar
	u.chromeBottom = bottom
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
	u.guide = newGuideLayer(u)
	if root, ok := u.root.(*fyne.Container); ok {
		root.Add(u.guide.root)
	}
	u.installDetailShortcuts()
}

func (u *ui) toggleTheme() {
	// The tray menu callback runs outside the Fyne goroutine. Applying a
	// theme and mutating canvas colors from there left the window painted with
	// the old palette until the next resize/reopen, so marshal everything to
	// the UI goroutine and force a full content refresh afterwards.
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		u.dark = !u.dark
		variant := theme.VariantLight
		if u.dark {
			variant = theme.VariantDark
		}
		// Replace the theme instead of mutating its variant. Fyne caches icon
		// rasters and themed resources per variant; mutating the theme leaves
		// toolbar icons, the tray menu and the guide on the previous palette.
		// SetTheme resets those caches and reapplies the theme to every window.
		u.app.Settings().SetTheme(newInkTheme(variant))
		u.app.Preferences().SetBool("dark", u.dark)
		u.applyTheme()
		u.updateLoginChip()
		u.updateDeviceChip()
		u.updateCloudChip()
		u.refreshTrayMenu()
		applyWindowsTitleBar(u.win.Title(), u.dark)
		// Region-level refresh: chrome (title/toolbar/footer), visible cards
		// and overlays only. Repainting the whole content tree also rebuilt
		// every placeholder and hidden widget on large libraries.
		for _, object := range []fyne.CanvasObject{u.titleHost, u.chromeTop, u.chromeBottom, u.emptyLabel, u.empty, u.loginOverlay} {
			if object != nil && object.Visible() {
				object.Refresh()
			}
		}
		// applyTheme already refreshed the detail sheet; refreshing it twice
		// rebuilt every note card during the theme switch.
		if canvas := u.win.Canvas(); canvas != nil && canvas.Overlays() != nil {
			for _, overlay := range canvas.Overlays().List() {
				overlay.Refresh()
			}
		}
	})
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
	if u.statusBg != nil {
		fill := "#0f172a"
		if !u.dark {
			fill = "#eef2f7"
		}
		u.statusBg.FillColor = hex(fill)
		u.statusBg.Refresh()
	}
	if u.loginBg != nil {
		fill := "#0b1220"
		if !u.dark {
			fill = "#f8fafc"
		}
		u.loginBg.FillColor = hex(fill)
		u.loginBg.Refresh()
	}
	for _, card := range u.allCards {
		card.applyTheme()
	}
	// Detached cards parked in the free pool are not in allCards, but they can
	// be remounted by a later render (e.g. after narrowing a search below the
	// virtual-grid threshold); theme them now so they do not reappear with the
	// previous palette.
	for _, card := range u.freeCards {
		card.applyTheme()
	}
	if u.customBarBg != nil {
		u.customBarBg.FillColor = theme.Color(theme.ColorNameBackground)
		u.customBarBg.Refresh()
	}
	u.updateMaximizeIcon()
	if u.guide != nil {
		u.guide.applyTheme()
	}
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
		return hex("#16a34a")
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
	label := "Kindle USB 已连接 · 点击查看"
	if u.svc.RootPath() == "" {
		state, label = chipOff, "Kindle USB 未连接 · 点击查看"
	}
	tone := statusTone(state, u.dark)
	u.kindleChip.SetStatus(label, tone, state)
	if u.customKindle != nil {
		u.customKindle.SetStatus(label, tone, state)
	}
	u.noteConnection("device", state == chipOn)
}

func (u *ui) updateCloudChip() {
	if u.cloudChip == nil {
		return
	}
	state, label := chipOff, "Kindle 云端 未授权 · 点击连接"
	if u.svc.CloudAuthorized() {
		if target := u.svc.CloudTarget(); target != "" {
			state, label = chipOn, "Kindle 云端 已授权 · 点击管理 · …"+serialSuffix(target)
		} else {
			state, label = chipBusy, "Kindle 云端 已授权，未选择设备 · 点击设置"
		}
	}
	tone := statusTone(state, u.dark)
	u.cloudChip.SetStatus(label, tone, state)
	if u.customCloud != nil {
		u.customCloud.SetStatus(label, tone, state)
	}
}

func (u *ui) start() {
	u.bindStatusTips()
	u.updateLoginChip()
	u.updateDeviceChip()
	u.updateCloudChip()
	u.checkStorageHealth()
	if u.svc.LocalOnly() {
		u.refreshCatalog(false)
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
	if u.searchTimer != nil {
		u.searchTimer.Stop()
	}
	if u.guideStartTimer != nil {
		u.guideStartTimer.Stop()
	}
	if u.guide != nil {
		u.guide.Stop()
	}
	// D1: the three-second budget covers browser cleanup too. Session.Close
	// can block on cmd.Wait/RemoveAll and must not run on the Fyne goroutine.
	deadline := time.Now().Add(3 * time.Second)
	if cleanup := u.authCleanup; cleanup != nil {
		u.authCleanup = nil
		u.browserWG.Add(1)
		go func() {
			defer u.browserWG.Done()
			cleanup()
		}()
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
	// Stop the queue and catalog before service.Close, but never block the
	// window indefinitely on an unresponsive network mount. The decision
	// ledger (D1) caps the whole wait at three seconds; on timeout Run skips
	// svc.Close and lets process exit reclaim the handles.
	wait := func(name string, wg *sync.WaitGroup) {
		if wg == nil {
			return
		}
		if time.Now().After(deadline) {
			u.shutdownTimedOut.Store(true)
			fmt.Fprintf(os.Stderr, "退出等待超时，跳过 %s\n", name)
			return
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			u.shutdownTimedOut.Store(true)
			fmt.Fprintf(os.Stderr, "退出等待超时，跳过 %s\n", name)
		}
	}
	wait("浏览器清理", &u.browserWG)
	wait("下载任务", &u.workerWG)
	wait("书架扫描", &u.catalogWG)
	if u.detail != nil {
		wait("详情读取", &u.detail.wg)
	}
	// Deletes own the filesystem. Keep this wait too, but within the same
	// deadline so a wedged mount cannot freeze the UI forever.
	wait("删除文件", &u.deleteFileWG)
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
	for _, c := range []*chip{u.loginChip, u.kindleChip, u.cloudChip, u.customLogin, u.customKindle, u.customCloud} {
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
	state, label := chipOn, "微信读书 已登录 · 点击切换账号"
	if active {
		state, label = chipBusy, "微信读书 登录中"
	} else if !u.svc.HasSession() {
		state, label = chipOff, "微信读书 未登录 · 点击登录"
	}
	u.setLoginChip(label, state)
	u.noteConnection("login", state == chipOn)
	u.refreshAccountIfChanged()
}

// refreshAccountIfChanged swaps the visible cache when the logged-in WeRead
// account changes. SQLite rows are already VID-scoped; the open sheet and
// warning badges must not keep showing the previous account's data.
func (u *ui) refreshAccountIfChanged() {
	vid := u.svc.AccountVID()
	if vid == u.accountVID {
		return
	}
	prev := u.accountVID
	u.accountVID = vid
	if prev == "local" && vid != "local" {
		u.svc.MergeLocalAccount()
	}
	if u.detail != nil && u.detail.visible {
		u.hideBookDetail()
	}
	u.syncWarn = map[string]string{}
	u.refreshCatalog(true)
}

func (u *ui) setStatus(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fyne.Do(func() { u.status.SetText(msg) })
}

// cloudLedgerRepairPending reports the service's post-upload reconcile
// marker. Amazon accepted the file but the SQLite ledger write failed; the
// GUI must not describe this as a retryable send failure.
func (u *ui) stateMarkerPresent(bookID, name string) bool {
	const markerTTL = 24 * time.Hour
	if u == nil || u.svc == nil || bookID == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(u.svc.Paths.StateDir, name))
	if err != nil {
		return false
	}
	var markers map[string]json.RawMessage
	if json.Unmarshal(data, &markers) != nil {
		return false
	}
	raw, ok := markers[bookID]
	if !ok {
		return false
	}
	// Do not let a stale marker sit in the status bar forever. E markers use
	// RFC3339 `at`; older reconcile markers used Unix `updated_at`. A marker
	// with neither timestamp cannot be aged, so treat it as stale rather than
	// show a permanent banner.
	var rec map[string]any
	if json.Unmarshal(raw, &rec) != nil {
		return false
	}
	var stamp time.Time
	for _, key := range []string{"at", "updated_at"} {
		switch v := rec[key].(type) {
		case string:
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				stamp = t
			}
		case float64:
			stamp = time.Unix(int64(v), 0)
		}
		if !stamp.IsZero() {
			break
		}
	}
	if stamp.IsZero() {
		return false
	}
	return time.Since(stamp) <= markerTTL
}

func (u *ui) cloudLedgerRepairPending(bookID string) bool {
	return u.stateMarkerPresent(bookID, "cloud-reconcile.json")
}

func (u *ui) cloudContentReused(bookID string) bool {
	return u.stateMarkerPresent(bookID, "content-reused.json")
}

func (u *ui) cloudContentChanged(bookID string) bool {
	return u.stateMarkerPresent(bookID, "content-changed.json")
}

// showCloudMarker reports a content-reuse/duplicate warning and lets the user
// acknowledge it. The service owns the marker file and performs the locked
// atomic delete; the GUI never rewrites it itself.
func (u *ui) showCloudMarker(title, message, kind string, b *model.Book) {
	if b == nil {
		return
	}
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		confirmDialog(title, message+"\n\n确认后不再显示此提示。", func(ok bool) {
			if !ok {
				return
			}
			if err := u.svc.AcknowledgeContentNotice(b.BookID, kind); err != nil {
				showErrorDialog(fmt.Errorf("确认提示失败：%w；请稍后重试", err), u.win)
				return
			}
			u.setStatus("已确认云端提示：%s", b.Title)
		}, u.win)
	})
}

// reportCloudSendOutcome renders the one status/notice policy shared by the
// toolbar send and the download-book job. noteErr is non-nil only when the
// caller ran a note sync first; syncedNotes distinguishes the plain send.
func (u *ui) reportCloudSendOutcome(b *model.Book, noteErr error, syncedNotes bool) {
	if b == nil {
		return
	}
	switch {
	case u.cloudContentChanged(b.BookID):
		u.setStatus("新内容已发送，旧云端副本可能仍在，请对账并删除旧 SKU：%s", b.Title)
		u.showCloudMarker("旧云端副本可能仍在",
			fmt.Sprintf("《%s》新内容已发送，旧云端副本可能仍在，请对账并删除旧 SKU。", b.Title),
			"changed", b)
	case u.cloudContentReused(b.BookID):
		u.setStatus("检测到旧投递记录，已按同内容处理，未重复发送；可连接 Kindle 对账确认：%s", b.Title)
		u.showCloudMarker("未重复发送",
			fmt.Sprintf("《%s》检测到旧投递记录，已按同内容处理，未重复发送；可连接 Kindle 对账确认。", b.Title),
			"reused", b)
	case b.CloudState == model.DeliveryMerged:
		// SendCloud reused a merged row: nothing was uploaded. Report what
		// actually happened instead of "账本待修复/Amazon 已接收".
		u.setStatus("云端副本已合并到 USB，本次未上传新内容：%s", b.Title)
		u.notify("未重复发送", fmt.Sprintf("《%s》的云端副本已合并到 USB，本次没有上传新内容。", b.Title))
	case u.cloudSendNeedsRepair(b.BookID):
		u.setStatus("已发送到 Kindle 云端；账本待修复，请勿重复发送：%s", b.Title)
		u.notify("云端已接收，账本待修复", fmt.Sprintf("《%s》Amazon 已接收，请勿重复发送；本地账本将在后续同步中修复。", b.Title))
	case noteErr != nil:
		u.setStatus("已发送到 Kindle 云端，但笔记同步未完成：%s", b.Title)
		u.notify("云端发送完成", fmt.Sprintf("《%s》已发送到 Kindle 云端；笔记同步未完成：%v", b.Title, noteErr))
	case syncedNotes:
		u.setStatus("已发送到 Kindle 云端并同步笔记：%s", b.Title)
		u.notify("云端发送完成", fmt.Sprintf("《%s》已发送到 Kindle 云端，连接 Wi-Fi 后会自动下载。", b.Title))
	default:
		u.setStatus("已发送到 Kindle 云端：%s（Wi-Fi 下载）", b.Title)
		u.notify("云端发送完成", fmt.Sprintf("《%s》已发送到 Kindle 云端，连接 Wi-Fi 后会自动下载。", b.Title))
	}
}

// cloudLedgerConfirmed reads the catalog back after an upload. If StateDir is
// unwritable, no reconcile marker survives, so the marker alone is not proof
// that the SQLite row was written. A missing/unreadable ledger is treated as
// unconfirmed; the GUI warns instead of inviting a duplicate send.
func (u *ui) cloudLedgerConfirmed(bookID string) bool {
	if u == nil || u.svc == nil || bookID == "" {
		return false
	}
	// Serialize with the refresh path exactly like refreshCatalogLocal: the
	// catalog scan and NormalizeCloudCopies touch the same staging/ledger files.
	u.catalogMu.Lock()
	books, err := u.svc.Catalog(false)
	u.catalogMu.Unlock()
	if err != nil {
		return false
	}
	for _, b := range books {
		if b != nil && b.BookID == bookID {
			return b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryDownloaded
		}
	}
	return false
}

func (u *ui) cloudSendNeedsRepair(bookID string) bool {
	return u.cloudLedgerRepairPending(bookID) || !u.cloudLedgerConfirmed(bookID)
}

// notify reports a completed operation through the OS notification area.
// Successful deletes used to end with a blocking dialog, which made the
// already-finished delete look like it had just run when the user pressed
// 完成. A notification keeps the result visible without blocking the grid.
func (u *ui) notify(title, message string) {
	fyne.Do(func() {
		if u.isClosed() || u.app == nil {
			return
		}
		sendDesktopNotification(u.app, title, message)
	})
}

// notifyDelete reports a terminal delete result through the notification area.
func (u *ui) notifyDelete(b *model.Book, err error) {
	fyne.Do(func() {
		if u.isClosed() || u.app == nil {
			return
		}
		title, message := "删除完成", fmt.Sprintf("已删除《%s》的 Kindle 文件、阅读进度与本地离线副本。", b.Title)
		if err != nil {
			title, message = "删除失败", fmt.Sprintf("删除《%s》失败：%v", b.Title, err)
		}
		sendDesktopNotification(u.app, title, message)
	})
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

// showBatchStep renders one batch frame. done is the number of completed
// books (the bar value); current is the 1-based book position shown in the
// status text, which is the running book for a start frame and the
// just-finished book for a terminal frame.
func (u *ui) showBatchStep(done, total, current int, title, label string) {
	if total <= 0 {
		return
	}
	u.progressMu.Lock()
	u.progressWant = true
	u.progressMu.Unlock()
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		// progressStatusAt is touched by the UI-side progress pump without
		// progressMu, so it must only be written from this callback.
		u.progressStatusAt = time.Time{}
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
		if current < 1 {
			current = 1
		}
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
	activeID := ""
	queue := 0
	u.jobsMu.Lock()
	if u.active != nil && u.active.book != nil {
		title = u.active.book.Title
		activeID = u.active.book.BookID
	}
	queue = len(u.queued)
	u.jobsMu.Unlock()
	u.progressMu.Lock()
	batchActive, batchDone, batchTotal, batchTitle := u.batchSnapshot()
	// A per-book job interleaved with a sync batch is not one of the batch's
	// books; counting its fraction against the batch would show the wrong
	// overall percentage and title.
	if batchActive && !u.batchIncludes(activeID) {
		batchActive = false
	}
	u.progressPhase = false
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

// setPhaseProgress feeds a stage-based completion fraction through the same
// latest-wins pump as chapter progress. It keeps the determinate bar (and its
// percentage label) visible during phases that report no chapter counter, so
// a single-book download no longer falls back to an indeterminate spinner.
func (u *ui) setPhaseProgress(fraction float64, label string) {
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	title := ""
	activeID := ""
	queue := 0
	u.jobsMu.Lock()
	if u.active != nil && u.active.book != nil {
		title = u.active.book.Title
		activeID = u.active.book.BookID
	}
	queue = len(u.queued)
	u.jobsMu.Unlock()
	u.progressMu.Lock()
	batchActive, batchDone, batchTotal, batchTitle := u.batchSnapshot()
	if batchActive && !u.batchIncludes(activeID) {
		batchActive = false
	}
	u.progressPhase = true
	u.progressFraction = fraction
	u.progressPhaseLabel = label
	u.progressDone, u.progressTotal, u.progressLabel = 0, 1, ""
	u.progressTitle, u.progressQueue = title, queue
	u.progressBatch, u.progressBatchDone, u.progressBatchTotal, u.progressBatchTitle = batchActive, batchDone, batchTotal, batchTitle
	u.progressWant = true
	u.progressMu.Unlock()
	u.progressOnce.Do(func() { go u.progressLoop() })
	select {
	case u.progressSignal <- struct{}{}:
	default:
	}
}

// phaseProgress maps a chapter counter into the [from,to] window of the job's
// overall progress. Late callbacks from a cancelled job are dropped exactly
// like jobProgress does for the chapter bar.
func (u *ui) phaseProgress(j *job, from, to float64, phase ...string) func(done, total int, label string) {
	name := "下载 EPUB"
	if len(phase) > 0 && phase[0] != "" {
		name = phase[0]
	}
	return func(done, total int, label string) {
		if j == nil || j.ctx.Err() != nil || total <= 0 {
			return
		}
		u.jobsMu.Lock()
		current := u.active == j
		u.jobsMu.Unlock()
		if !current {
			return
		}
		if done < 0 {
			done = 0
		}
		if done > total {
			done = total
		}
		text := fmt.Sprintf("%s %d/%d 章", name, done, total)
		if label != "" {
			text += " · " + label
		}
		u.setPhaseProgress(from+(to-from)*float64(done)/float64(total), text)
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
		phase, fraction, phaseLabel := u.progressPhase, u.progressFraction, u.progressPhaseLabel
		u.progressMu.Unlock()
		// DoAndWait is intentional: the next event may overwrite the pending
		// value only after this frame was consumed. This bounds the UI queue
		// to one progress callback instead of one per chapter.
		fyne.DoAndWait(func() {
			u.renderProgress(done, total, label, title, queue, batch, batchDone, batchTotal, batchTitle, phase, fraction, phaseLabel)
		})
	}
}

func (u *ui) renderProgress(done, total int, label, title string, queue int, batch bool, batchDone, batchTotal int, batchTitle string, phase bool, fraction float64, phaseLabel string) {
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
	chapterFraction := float64(done) / float64(total)
	if phase {
		chapterFraction = fraction
	}
	value := chapterFraction
	prefix := ""
	statusKind := "下载 EPUB"
	if batch && batchTotal > 0 {
		value = (float64(batchDone) + chapterFraction) / float64(batchTotal)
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

	// Phase frames carry their own complete status fragment. Keep the same
	// ~4 Hz live-region throttle as chapter announcements; a stage change is
	// therefore visible within 250 ms without spamming screen readers.
	if phase {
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
		desired := prefix + phaseLabel + queueText
		// A stage-change label must never be lost to the throttle: some phases
		// (AZW3 conversion) emit no later frame, so the footer would keep the
		// previous chapter text for the whole stage.
		if u.progressStatusAt.IsZero() || time.Since(u.progressStatusAt) >= 250*time.Millisecond ||
			u.status.Text != desired {
			u.status.SetText(desired)
			u.progressStatusAt = time.Now()
		}
		return
	}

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
		} else if u.detail == nil || !u.detail.visible {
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
	// Register the scan under jobsMu. shutdown sets closed and then waits on
	// catalogWG, so an Add after Wait has begun would be unsafe.
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		return
	}
	busy := u.active != nil || len(u.queued) > 0
	acquired := false
	if !busy && u.refreshing.CompareAndSwap(false, true) {
		u.catalogWG.Add(1)
		acquired = true
	}
	u.jobsMu.Unlock()
	if busy {
		u.setStatus("任务进行中，完成后自动刷新")
		return
	}
	if !acquired {
		// Remember the request: dropping it lets the in-flight scan apply a
		// snapshot that predates the job/account that asked for this refresh.
		u.refreshPending.Store(true)
		// Never downgrade a queued remote refresh to a local-only one: the
		// deferred rerun must satisfy every coalesced request.
		u.refreshPendingRemote.Store(u.refreshPendingRemote.Load() || withRemote)
		u.setStatus("正在刷新书架，请稍候…")
		return
	}
	u.setStatus("正在读取书架…")
	u.setBusy(true)
	gen := u.catalogGen.Add(1)
	go func() {
		defer u.catalogWG.Done()
		u.catalogMu.Lock()
		books, err := u.svc.Catalog(withRemote)
		// Renaming/rebuilding cloud copies must not run for a scan that has
		// already been invalidated, while a queued job owns the same files, or
		// during shutdown. The UI callback repeats these guards before
		// applying the result.
		if gen == u.catalogGen.Load() && !u.isClosed() && !u.jobsBusy() {
			u.svc.NormalizeCloudCopies(context.Background(), books)
		}
		dups := u.svc.KindleDuplicates(books)
		u.catalogMu.Unlock()
		fyne.Do(func() {
			defer func() {
				u.refreshing.Store(false)
				if u.refreshPending.Swap(false) {
					remote := u.refreshPendingRemote.Swap(false)
					if !u.isClosed() {
						u.refreshCatalog(remote)
					}
				}
			}()
			if u.isClosed() || gen != u.catalogGen.Load() {
				return
			}
			// A job started while the scan was in flight owns the progress
			// bar and the catalog writes. Leave both alone; queue drain will
			// trigger a fresh scan.
			if u.jobsBusy() {
				return
			}
			if err != nil {
				// Catalog can fail only because the remote shelf fetch failed;
				// the local scan is still valid and must stay visible so an
				// offline/rate-limited WeRead account does not blank the grid.
				// Remote-only shelf entries are absent from that scan, so carry
				// them over instead of dropping them until the next success.
				merged := append([]*model.Book(nil), books...)
				seen := make(map[string]bool, len(merged))
				for _, b := range merged {
					seen[b.BookID] = true
				}
				for _, old := range u.catalog {
					if old.Source == "remote" && !seen[old.BookID] {
						seen[old.BookID] = true
						merged = append(merged, old)
					}
				}
				// The failed scan could not merge the WeRead shelf into locally
				// cached books, so carry their cloud state over from the catalog
				// already on screen (the local-only scan does not set it).
				previous := make(map[string]*model.Book, len(u.catalog))
				for _, old := range u.catalog {
					previous[old.BookID] = old
				}
				for _, b := range merged {
					old := previous[b.BookID]
					if old == nil {
						continue
					}
					b.InWeRead = b.InWeRead || old.InWeRead
					if b.ReadingProgress == 0 && b.ReadingUpdated == 0 {
						b.ReadingProgress, b.ReadingUpdated = old.ReadingProgress, old.ReadingUpdated
					}
					if b.CoverURL == "" {
						b.CoverURL = old.CoverURL
					}
				}
				sort.SliceStable(merged, func(i, j int) bool {
					return strings.ToLower(merged[i].Title) < strings.ToLower(merged[j].Title)
				})
				u.applyCatalog(merged)
				if u.healthBtn.Visible() || booksHaveUnknownCounts(merged) {
					u.checkStorageHealth()
				}
				u.refreshLocalProgress(gen)
				u.hideProgress()
				u.setBusy(false)
				u.refreshing.Store(false)
				if service.WeReadAPIDisabled(err.Error()) {
					u.setStatus("微信读书 API 未开启；请按弹窗提示开通")
					if !u.apiHelpShown {
						u.apiHelpShown = true
						showInformation("微信读书 API 未开启", service.WeReadAPIHelp, u.win)
					}
				} else {
					u.setStatus("读取书架失败: %s", err)
					if strings.Contains(err.Error(), "登录态") || strings.Contains(err.Error(), "-2012") {
						u.showLogin()
					} else {
						// An offline/API-limited first run still has a valid
						// shelf snapshot; start the tour without waiting for a
						// later successful scan.
						u.maybeStartGuide()
					}
				}
				return
			}
			u.applyCatalog(books)
			if u.healthBtn.Visible() || booksHaveUnknownCounts(books) {
				u.checkStorageHealth()
			}
			u.promptKindleDuplicates(dups)
			u.hideProgress()
			u.setBusy(false)
			u.setStatus("%s", u.catalogStatus())
			u.refreshLocalProgress(gen)
			// Release the refresh gate before starting the tour so it plans
			// against a fully settled catalog, not a half-loaded grid.
			u.refreshing.Store(false)
			u.maybeStartGuide()
		})
	}()
}

// refreshLocalProgress fills the Kindle half of the card progress bars. It
// runs after a catalog scan, one book at a time, and only for books whose
// local position cache is still empty. Catalog itself must stay cheap.
func (u *ui) refreshLocalProgress(gen int64) {
	if !u.localProgressRunning.CompareAndSwap(false, true) {
		// Remember the newest generation; the running pass aborts on its gen
		// mismatch, so without this the request would be lost.
		u.localProgressPending.Store(gen)
		return
	}
	// Snapshot the fields this pass needs on the UI goroutine. The live
	// catalog books are mutated by job results and delete overlays on the UI
	// thread, so handing those pointers to the worker would race on
	// Shelf/LocalAZW3/LocalReadingProgress. A value copy is private.
	books := make([]model.Book, 0, len(u.catalog))
	for _, b := range u.catalog {
		if b == nil || !b.LocalAZW3 || b.Shelf == "" || b.LocalReadingProgress >= 0 {
			continue
		}
		books = append(books, *b)
	}
	go func() {
		defer func() {
			u.localProgressRunning.Store(false)
			if next := u.localProgressPending.Swap(0); next != 0 && next == u.catalogGen.Load() && !u.isClosed() {
				fyne.Do(func() { u.refreshLocalProgress(next) })
			}
		}()
		for i := range books {
			b := &books[i]
			if u.isClosed() || gen != u.catalogGen.Load() {
				return
			}
			percent, err := u.svc.RefreshLocalReadingProgress(b)
			if err != nil || percent < 0 {
				continue
			}
			id := b.BookID
			fyne.Do(func() {
				if u.isClosed() || gen != u.catalogGen.Load() {
					return
				}
				cb := u.bookByID(id)
				if cb == nil {
					return
				}
				cb.LocalReadingProgress = percent
				u.repaintBook(cb)
			})
		}
	}()
}

// promptKindleDuplicates asks once per book which copy to keep. Keeping USB
// is the default recommendation because it preserves the user's plain
// filename; either choice ends with the plain USB name.
func (u *ui) promptKindleDuplicates(dups []service.KindleDuplicate) {
	for _, dup := range dups {
		if dup.Book == nil || u.dedupPrompted[dup.Book.BookID] {
			continue
		}
		u.dedupPrompted[dup.Book.BookID] = true
		dup := dup
		body := widget.NewLabel(fmt.Sprintf(
			"《%s》同时存在 USB 版和云端版：\n\nUSB：%s\n云端：%s\n\n保留哪个？保留后统一使用 USB 文件名，另一个文件会被删除。",
			dup.Book.Title, filepath.Base(dup.USBPath), filepath.Base(dup.CloudPath)))
		body.Wrapping = fyne.TextWrapWord
		var d *dialog.CustomDialog
		d = dialog.NewCustom("发现重复书目", "稍后处理", container.NewVBox(body,
			container.NewHBox(
				widget.NewButton("保留 USB（推荐）", func() {
					d.Hide()
					u.reconcileKindleChoice(dup, model.TransportUSB)
				}),
				widget.NewButton("保留云端", func() {
					d.Hide()
					u.reconcileKindleChoice(dup, model.TransportCloud)
				}),
			)), u.win)
		d.Show()
	}
}

func (u *ui) reconcileKindleChoice(dup service.KindleDuplicate, keep model.Transport) {
	u.setStatus("正在合并《%s》的重复文件…", dup.Book.Title)
	u.setBusy(true)
	// ReconcileKindle mutates the Book's transport/path fields. Hand the
	// goroutine a private copy instead of the live catalog pointer the UI
	// reads; the follow-up catalog refresh re-reads the merged state.
	snap := *dup.Book
	dup.Book = &snap
	// Register under jobsMu so shutdown waits for the file/ledger work before
	// closing SQLite and unmounting the Kindle.
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		return
	}
	u.workerWG.Add(1)
	u.jobsMu.Unlock()
	go func() {
		defer u.workerWG.Done()
		err := u.svc.ReconcileKindle(context.Background(), []service.KindleDuplicate{dup}, map[string]model.Transport{dup.Book.BookID: keep})
		fyne.Do(func() {
			if u.isClosed() {
				return
			}
			u.setBusy(false)
			u.hideProgress()
			if err != nil {
				u.jobNotifyError("合并失败", err)
			} else {
				u.setStatus("已合并重复书目：%s", dup.Book.Title)
				u.notify("重复书目已合并", fmt.Sprintf("《%s》只保留一个文件。", dup.Book.Title))
			}
			// A local-only scan here would drop every WeRead-shelf-only entry
			// from the grid until a later remote refresh.
			u.refreshCatalog(true)
		})
	}()
}

// refreshCatalogLocal refreshes disk/state while a queue is running, without
// toggling the global busy state or touching the network.
func (u *ui) refreshCatalogLocal() {
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		return
	}
	u.catalogWG.Add(1)
	u.jobsMu.Unlock()
	defer u.catalogWG.Done()
	gen := u.catalogGen.Add(1)
	// Run the scan on the queue worker goroutine, not in a background
	// goroutine: Catalog reads App.State/App.Ledger maps, and the next queued
	// job writes them (RecordState/DeleteKindle/MarkNotesSynced). Overlapping
	// them can abort the process with a concurrent map read/write fatal error.
	u.catalogMu.Lock()
	books, err := u.svc.Catalog(false)
	u.catalogMu.Unlock()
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
	u.catalogScanned.Store(true)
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
			// A scan that raced the delete may carry the pre-delete delivery
			// row; clear the transport too so the card cannot show a ghost
			// cloud badge after the delete finished.
			b.Transport = ""
			b.CloudState = model.DeliveryDeleted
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
		old := d.book
		seq := u.notesSeq.Load()
		// CacheLoaded matters: an initial load started for the old pointer may
		// still be in flight, and its callback is rejected by the pointer
		// check, so the sheet would stay on the loading placeholder forever.
		sameNotes := d.cacheLoaded && d.noteSeq == seq &&
			old.WereadNotes == b.WereadNotes &&
			old.PublicNotes == b.PublicNotes &&
			old.LocalNotes == b.LocalNotes &&
			old.LocalPublicNotes == b.LocalPublicNotes
		d.noteSeq = seq
		d.book = b
		d.updateHeader()
		if d.infoLoading {
			// The in-flight info read also holds the stale pointer; re-arm it
			// for the rebuilt book instead of leaving infoLoading stuck true.
			d.infoLoading = false
			d.ensureInfo()
		}
		if sameNotes {
			// Catalog refreshes replace book pointers but usually not note
			// data; rebuilding every visible note card on each queue drain was
			// wasted UI-thread work.
			return
		}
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
	oldCards := u.cards
	u.cards = make(map[string]*bookCard, len(filtered))
	// Keep one card per catalog book even while filtered out, so widening or
	// clearing the search query does not rebuild hidden cards.
	live := make(map[string]bool, len(u.catalog))
	for _, b := range u.catalog {
		live[b.BookID] = true
	}
	recycle := func(card *bookCard) {
		// A removed card receives no MouseOut from Fyne; stop its hover and
		// title-marquee timers before it sits (or is dropped) in the pool.
		card.detach()
		if len(u.freeCards) < gridWindowThreshold {
			u.freeCards = append(u.freeCards, card)
		}
	}
	for id, card := range u.allCards {
		if !live[id] {
			delete(u.allCards, id)
			recycle(card)
		}
	}
	shown := make(map[string]bool, len(filtered))
	for _, b := range filtered {
		shown[b.BookID] = true
	}
	for id, card := range u.allCards {
		if !shown[id] {
			// Filtered-out cards leave the grid without a MouseOut; stop any
			// running marquee/hover timer that would otherwise keep firing.
			card.detach()
		}
	}
	u.gridBooks = filtered
	u.virtualGrid = len(filtered) > gridWindowThreshold
	objs := make([]fyne.CanvasObject, len(filtered))
	if u.virtualGrid {
		// Widget-level virtualization: offscreen slots are transparent
		// placeholders. Real bookCard widgets are created only for the rows
		// near the viewport, so a 500-book library does not build 500 widget
		// trees up front.
		for i := range objs {
			objs[i] = u.takePlaceholder()
		}
	} else {
		for i, b := range filtered {
			card := u.cardFor(b)
			u.cards[b.BookID] = card
			if _, wasShown := oldCards[b.BookID]; !wasShown {
				card.refreshCounts()
			}
			if !card.cover.Visible() {
				u.loadCover(b, func(img image.Image) {
					if u.allCards[b.BookID] == card {
						card.showCover(img)
					}
				})
			}
			objs[i] = card
		}
	}
	u.grid.Objects = objs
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
	u.relayoutCatalog()
	u.applyGridWindow()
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
		if u.selected != keep {
			u.selectBook(keep)
		}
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
// resizeObserver forwards Resize to its content and runs a callback after the
// new size is applied. The virtual grid uses it to materialize rows that a
// window resize makes visible; Fyne's own List/GridWrap widgets do the same.
type resizeObserver struct {
	widget.BaseWidget
	content  fyne.CanvasObject
	onResize func()
}

func newResizeObserver(content fyne.CanvasObject, onResize func()) *resizeObserver {
	r := &resizeObserver{content: content, onResize: onResize}
	r.ExtendBaseWidget(r)
	return r
}

func (r *resizeObserver) Resize(size fyne.Size) {
	if size == r.Size() {
		return
	}
	r.BaseWidget.Resize(size)
	if r.onResize != nil {
		r.onResize()
	}
}

func (r *resizeObserver) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(r.content)
}

func newGridPlaceholder() fyne.CanvasObject {
	return canvas.NewRectangle(color.Transparent)
}

func (u *ui) takePlaceholder() fyne.CanvasObject {
	if n := len(u.placeholderPool); n > 0 {
		ph := u.placeholderPool[n-1]
		u.placeholderPool = u.placeholderPool[:n-1]
		return ph
	}
	return newGridPlaceholder()
}

// cardFor reuses or creates the real widget for a catalog book. Covers are
// loaded by the caller only when the card is visible.
func (u *ui) cardFor(b *model.Book) *bookCard {
	if card := u.allCards[b.BookID]; card != nil {
		card.rebind(b)
		return card
	}
	var card *bookCard
	if n := len(u.freeCards); n > 0 {
		card = u.freeCards[n-1]
		u.freeCards = u.freeCards[:n-1]
		card.rebind(b)
		// The book may have changed while the card sat in the free pool.
		card.refreshCounts()
	} else {
		card = newBookCard(u, b)
	}
	u.allCards[b.BookID] = card
	return card
}

// applyGridWindow shows only the rows near the viewport. Fyne's software
// painter walks every visible card, so hiding far-off rows keeps a many-book
// library scrollable; covers for newly visible cards load on demand.
func (u *ui) applyGridWindow() {
	if u.grid == nil || u.gridLayout == nil || u.catalogScroll == nil {
		return
	}
	if !u.virtualGrid {
		return
	}
	if len(u.gridBooks) != len(u.grid.Objects) {
		return
	}
	cols := u.gridLayout.columns(u.gridLayout.width)
	if cols < 1 {
		cols = 1
	}
	rowH := u.gridLayout.height + u.gridLayout.gap
	if rowH <= 0 {
		return
	}
	offset := u.catalogScroll.Offset.Y
	viewH := u.catalogScroll.Size().Height
	first := int(offset/rowH) - gridOverscanRows
	last := int((offset+viewH)/rowH) + gridOverscanRows
	changed := false
	for i, obj := range u.grid.Objects {
		row := i / cols
		visible := row >= first && row <= last
		card, isCard := obj.(*bookCard)
		if isCard && !visible {
			card.detach()
			ph := u.takePlaceholder()
			ph.Resize(obj.Size())
			ph.Move(obj.Position())
			u.grid.Objects[i] = ph
			delete(u.cards, card.book.BookID)
			delete(u.allCards, card.book.BookID)
			if len(u.freeCards) < gridWindowThreshold {
				u.freeCards = append(u.freeCards, card)
			}
			changed = true
			continue
		}
		if visible && !isCard {
			b := u.gridBooks[i]
			if ph, ok := obj.(*canvas.Rectangle); ok {
				if len(u.placeholderPool) < gridWindowThreshold {
					u.placeholderPool = append(u.placeholderPool, ph)
				}
			}
			card = u.cardFor(b)
			card.applyTheme()
			if u.detail != nil && u.detail.visible {
				card.Disable()
			} else {
				card.Enable()
			}
			card.Resize(obj.Size())
			card.Move(obj.Position())
			u.grid.Objects[i] = card
			u.cards[b.BookID] = card
			if !card.cover.Visible() {
				u.loadCover(b, func(img image.Image) {
					if u.allCards[b.BookID] == card {
						card.showCover(img)
					}
				})
			}
			changed = true
			continue
		}
		if visible && isCard && !card.cover.Visible() {
			b := card.book
			u.loadCover(b, func(img image.Image) {
				if u.allCards[b.BookID] == card {
					card.showCover(img)
				}
			})
		}
	}
	// renderCatalog resets every virtual slot to a placeholder, so a card
	// whose row is outside the new window is not visited by the loop above.
	// Detach and recycle it here; otherwise its marquee/hover timers keep
	// firing on a widget that is no longer mounted.
	for id, card := range u.allCards {
		if u.cards[id] == card {
			continue
		}
		card.detach()
		delete(u.allCards, id)
		if len(u.freeCards) < gridWindowThreshold {
			u.freeCards = append(u.freeCards, card)
		}
	}
	if changed {
		u.grid.Refresh()
	}
}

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
	// Kindle connection state already lives in the titlebar chip and the
	// selected-book detail row; repeating it here duplicated the footer.
	return fmt.Sprintf("微信读书 %d 本", inWeRead)
}

func (u *ui) showEmptyDetail() {
	if u.detailBar != nil {
		// The persistent hover hint below already carries this instruction.
		u.detailBar.SetText("")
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
	if noteCountsKnown(b) {
		b.NotesOutOfSync = b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes
	} else {
		b.NotesOutOfSync = false
	}
	if b.NotesOutOfSync {
		b.Stale = true
		b.Status = "有更新"
	}
	if card := u.cards[b.BookID]; card != nil {
		card.refreshCounts()
	}
	u.selectBook(b)
}

// handleCatalogKey moves the selection through the visible grid when the
// canvas owns focus. Cards stay pointer-driven; this avoids focus coupling to
// recycled virtualized cards while making the catalog keyboard-operable.
func (u *ui) handleCatalogKey(ev *fyne.KeyEvent) bool {
	if ev == nil || len(u.gridBooks) == 0 || u.gridLayout == nil {
		return false
	}
	if u.detail != nil && u.detail.visible {
		return false
	}
	if u.loginOverlay != nil && u.loginOverlay.Visible() {
		return false
	}
	if u.win != nil && u.win.Canvas() != nil && u.win.Canvas().Overlays().Top() != nil {
		return false
	}
	idx := 0
	if u.selected != nil {
		for i, b := range u.gridBooks {
			if b.BookID == u.selected.BookID {
				idx = i
				break
			}
		}
	}
	cols := 1
	if u.gridLayout.width > 0 {
		cols = u.gridLayout.columns(u.gridLayout.width)
	}
	if cols < 1 {
		cols = 1
	}
	next := idx
	switch ev.Name {
	case fyne.KeyLeft:
		next--
	case fyne.KeyRight:
		next++
	case fyne.KeyUp:
		next -= cols
	case fyne.KeyDown:
		next += cols
	case fyne.KeyHome:
		next = 0
	case fyne.KeyEnd:
		next = len(u.gridBooks) - 1
	case fyne.KeyReturn, fyne.KeyEnter:
		if u.selected != nil {
			u.showBookDetail(u.selected, detailOverview)
		}
		return true
	default:
		return false
	}
	if next < 0 {
		next = 0
	}
	if next >= len(u.gridBooks) {
		next = len(u.gridBooks) - 1
	}
	u.selectBook(u.gridBooks[next])
	if u.catalogScroll != nil && u.gridLayout != nil {
		row := next / cols
		y := float32(row) * (u.gridLayout.height + u.gridLayout.gap)
		u.catalogScroll.ScrollToOffset(fyne.NewPos(0, y))
		u.applyGridWindow()
	}
	return true
}

func (u *ui) selectBook(b *model.Book) {
	if b == nil {
		u.showEmptyDetail()
		return
	}
	oldID := ""
	if u.selected != nil {
		oldID = u.selected.BookID
	}
	u.selected = b
	if oldID != "" && oldID != b.BookID {
		if card := u.cards[oldID]; card != nil {
			card.updateBorder()
		}
	}
	if card := u.cards[b.BookID]; card != nil {
		card.updateBorder()
	}
	if u.detailBar != nil {
		u.detailBar.SetText(bookDetailLine(b, u.svc.RootPath()))
	}
	if u.detailBtn != nil {
		if u.detail != nil && u.detail.visible {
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
		if busy || (u.detail != nil && u.detail.visible) {
			u.progressBtn.Disable()
		} else {
			u.progressBtn.Enable()
		}
	}
	// Enqueue/selection can change which actions are valid without changing
	// the selected book. Refresh the open sheet's row so it shows 取消 rather
	// than a stale 同步/删除 pair while the job is already queued.
	if u.detail != nil && u.detail.visible && u.detail.book != nil && u.detail.book.BookID == b.BookID {
		u.detail.updateActions()
	}
}

func (u *ui) setHint(text string) {
	// Hover sweeps call this on every card transition. Label.SetText dirties
	// the whole canvas even when the value is identical, so skip no-op updates.
	if u.hint != nil && u.hint.Text != text {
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

func (u *ui) showBookDetail(b *model.Book, section detailSection) {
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
	if u.guide != nil {
		u.guide.Pause()
	}
	u.detail.showBook(b, section)
}

func bookDetailLine(b *model.Book, root string) string {
	kindle := ""
	if root != "" {
		kindle = "Kindle: " + b.Status
		if b.Status == "" {
			kindle = "Kindle: 未下载"
		}
	} else if b.Transport == model.TransportCloud {
		kindle = "云端：" + b.Status
		if b.Status == "" {
			kindle = "云端：已发送"
		}
	}
	sync := "—"
	switch {
	case !noteCountsKnown(b):
		sync = "计数未知"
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
	line := fmt.Sprintf("%s  |  %s", b.Title, author)
	if kindle != "" {
		line += "  |  " + kindle
	}
	if noteCountsKnown(b) {
		line += fmt.Sprintf("  |  笔记 本地%d / 云端%d / 书友%d  |  %s",
			b.NotesCount, b.WereadNotes, b.PublicNotes, sync)
	} else {
		line += "  |  笔记计数未知（缓存读取失败）  |  " + sync
	}
	if len(b.AliasPaths) > 0 {
		line += fmt.Sprintf("  |  ASIN 同名文件%d", len(b.AliasPaths))
	}
	return line
}

const (
	gridWindowThreshold = 80
	gridOverscanRows    = 2
)

const (
	coverThumbWidth  = 224 // 2x the 112px grid card, enough for the detail sheet
	coverThumbHeight = 300
	coverCacheMax    = 256
)

// coverThumb bounds the decoded cover to roughly twice its largest display
// size. Keeping a 600x900 source meant the software painter downscaled a
// large NRGBA on every repaint; the thumbnail cuts that work by an order of
// magnitude while staying sharp at 2x density.
func coverThumb(src image.Image, maxW, maxH int) image.Image {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxW && h <= maxH {
		return src
	}
	scale := float64(maxW) / float64(w)
	if hs := float64(maxH) / float64(h); hs < scale {
		scale = hs
	}
	dw, dh := int(float64(w)*scale+0.5), int(float64(h)*scale+0.5)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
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
	// A book shows one card, so a request for its current URL supersedes any
	// in-flight decode requested for an earlier URL of the same book. Drop
	// those waiters: otherwise whichever decode finishes last paints, and a
	// slow legacy (empty-URL) load can overwrite the newer image with no
	// later reload because the cover then counts as visible.
	prefix := b.BookID + "\x00"
	for pendingKey := range u.coverPending {
		if pendingKey != key && strings.HasPrefix(pendingKey, prefix) {
			delete(u.coverPending, pendingKey)
		}
	}
	if img := u.coverCache[key]; img != nil {
		u.coverMu.Unlock()
		apply(img)
		return
	}
	if waiters, pending := u.coverPending[key]; pending {
		// A decode is already in flight; attach this card's apply callback
		// instead of launching a duplicate HTTP/disk read and decode.
		u.coverPending[key] = append(waiters, apply)
		u.coverMu.Unlock()
		return
	}
	u.coverPending[key] = []func(image.Image){apply}
	u.coverMu.Unlock()
	// Snapshot the book for the worker: catalog merge paths write
	// CoverURL/InWeRead fields on the live pointer from the Fyne goroutine.
	snap := *b
	go func() {
		u.coverSem <- struct{}{}
		defer func() { <-u.coverSem }()
		// Cover still tries the on-disk cache (including legacy PNG caches)
		// even when the catalog has no URL for this book.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := u.svc.Cover(ctx, &snap)
		var decoded image.Image
		if err == nil {
			decoded, _, err = image.Decode(bytes.NewReader(data))
		}
		if err == nil {
			decoded = coverThumb(decoded, coverThumbWidth, coverThumbHeight)
		}
		u.coverMu.Lock()
		if decoded != nil {
			if len(u.coverCache) >= coverCacheMax {
				for old := range u.coverCache {
					delete(u.coverCache, old)
					break
				}
			}
			u.coverCache[key] = decoded
		} else {
			// A failed decode never calls its waiters; clear the entry so a
			// later render can retry.
			delete(u.coverPending, key)
		}
		u.coverMu.Unlock()
		if decoded == nil {
			return
		}
		fyne.Do(func() {
			// Read the waiters at delivery time: a newer URL request for this
			// book may have superseded this decode while it was queued, in
			// which case there is nothing left to paint.
			u.coverMu.Lock()
			waiters := u.coverPending[key]
			delete(u.coverPending, key)
			u.coverMu.Unlock()
			for _, fn := range waiters {
				fn(decoded)
			}
			// The first-run tour plans its steps from visible cards; starting it
			// before the async covers land silently dropped the cover/title/count
			// steps forever. Retry now that at least one cover can be a target.
			u.maybeStartGuide()
		})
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
	case "download-book", "download-book-force":
		return "下载并同步笔记"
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
		// SetText only re-lays the button at its old size; the surrounding
		// HBox/Border keep the pre-change MinSize, so the longer label spilled
		// over the next footer action. Refresh the footer so it reflows.
		if u.chromeBottom != nil {
			u.chromeBottom.Refresh()
		}
	})
}

// bookJobBusy reports whether a job for the book is active or queued.
func (u *ui) bookJobBusy(id string) bool {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book != nil && u.active.book.BookID == id {
		return true
	}
	for _, j := range u.queued {
		if j.book != nil && j.book.BookID == id {
			return true
		}
	}
	return false
}

func (u *ui) activeJobTarget(id string) string {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book != nil && u.active.book.BookID == id {
		return u.active.target
	}
	return ""
}

// cancelBookJob cancels the active job or removes the queued one; toggleJob
// owns the existing confirmation/queue semantics.
func (u *ui) cancelBookJob(b *model.Book) {
	if b == nil {
		return
	}
	u.jobsMu.Lock()
	active := u.active
	var target string
	if active != nil && active.book != nil && active.book.BookID == b.BookID {
		target = active.target
	} else {
		for _, j := range u.queued {
			if j.book != nil && j.book.BookID == b.BookID {
				target = j.target
				break
			}
		}
	}
	u.jobsMu.Unlock()
	if target != "" {
		u.toggleJob(b, target)
	}
}

// cancelDownloadJob is the cover badge's cancel action. It cancels the
// download/sync job that made the badge busy, not an unrelated job (such as a
// reading-progress push) that happens to be active for the same book.
func (u *ui) cancelDownloadJob(b *model.Book) {
	if b == nil {
		return
	}
	u.jobsMu.Lock()
	active := u.active
	var target string
	if active != nil && active.book != nil && active.book.BookID == b.BookID && isDownloadTarget(active.target) {
		target = active.target
	} else {
		for _, j := range u.queued {
			if j.book != nil && j.book.BookID == b.BookID && isDownloadTarget(j.target) {
				target = j.target
				break
			}
		}
	}
	u.jobsMu.Unlock()
	if target != "" {
		u.toggleJob(b, target)
	}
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
					u.showBatchStep(done, total, done, "", "已取消一本")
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
		showInformation("下载队列", "当前没有正在下载或排队的任务。", u.win)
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
			u.confirmCancelJob(title, func() {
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
				// The worker reports the terminal outcome; do not claim success
				// before the job actually stops.
				u.updateQueueButton()
				if closeDialog != nil {
					closeDialog()
				}
			})
			return
		}
		if u.removeQueuedJob(j) {
			u.notify("已移除任务", fmt.Sprintf("《%s》的%s已从队列移除。", title, jobTargetLabel(j.target)))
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
	if active && j.target == "delete-kindle" {
		// The delete worker cannot be interrupted once it starts. Showing a
		// cancel button here would promise something the system cannot do.
		return container.NewBorder(nil, nil, nil, widget.NewLabel("处理中…"), label)
	}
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
	// The delete overlay keeps Shelf/Staged only so a failed delete can be
	// restored. A new download/sync must not inherit them as proof of a local
	// artifact, or the result handler marks the book 已入书架 without a file.
	if target != "delete-kindle" && target != "progress" && u.deletedIDs[b.BookID] {
		copied.Shelf, copied.Staged, copied.LocalAZW3 = "", "", false
	}
	j := &job{book: &copied, target: target, ctx: ctx, cancel: cancel}
	u.jobsMu.Lock()
	if u.closed {
		u.jobsMu.Unlock()
		cancel()
		return
	}
	// A delete owns this book's files until it retires. Letting a new
	// download/sync run concurrently would rebuild files the delete is about
	// to remove (or vice versa).
	if target != "delete-kindle" && target != "progress" && u.deleting[b.BookID] {
		u.jobsMu.Unlock()
		cancel()
		u.setStatus("《%s》正在删除中，请稍候", b.Title)
		return
	}
	// One book owns one download/build job. A second click must not enqueue a
	// duplicate behind the active one.
	if target == "download-book" || target == "download-book-force" || target == "kindle" {
		busy := u.active != nil && u.active.book != nil &&
			u.active.book.BookID == b.BookID &&
			(u.active.target == "download-book" || u.active.target == "download-book-force" || u.active.target == "kindle")
		for _, queued := range u.queued {
			if queued.book != nil && queued.book.BookID == b.BookID &&
				(queued.target == "download-book" || queued.target == "download-book-force" || queued.target == "kindle") {
				busy = true
				break
			}
		}
		if busy {
			u.jobsMu.Unlock()
			cancel()
			u.setStatus("《%s》正在下载中，请稍候", b.Title)
			return
		}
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
		// Add under jobsMu before shutdown can set closed and wait.
		u.workerWG.Add(1)
	}
	remaining := len(u.queued)
	u.jobsMu.Unlock()

	// A new download/sync owns the book again; clear a stale delete overlay.
	// A read-only progress action must not count as re-download.
	if target != "delete-kindle" && target != "progress" {
		if u.deleting[b.BookID] {
			u.deleteSuperseded[b.BookID] = true
		}
		delete(u.deletedIDs, b.BookID)
		// syncWarn is cleared only by a successful public pull, not by merely
		// queueing another action.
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
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book != nil && u.active.book.BookID == id && isSyncTarget(u.active.target) {
		return true
	}
	for _, j := range u.queued {
		if j.book != nil && j.book.BookID == id && isSyncTarget(j.target) {
			return true
		}
	}
	return false
}

func isSyncTarget(target string) bool {
	return target == "sync-full" || target == "force-update"
}

func isDownloadTarget(target string) bool {
	return target == "download-book" || target == "download-book-force" || target == "kindle" || isSyncTarget(target)
}

// downloadPending keeps a card in its busy state while any download/build
// job owns the book. It is separate from syncPending because the download
// badge must show progress even when the sync badge is hidden.
func (u *ui) downloadPending(id string) bool {
	if id == "" {
		return false
	}
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	if u.active != nil && u.active.book != nil && u.active.book.BookID == id && isDownloadTarget(u.active.target) {
		return true
	}
	for _, j := range u.queued {
		if j.book != nil && j.book.BookID == id && isDownloadTarget(j.target) {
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
	u.batchInitial = len(plans)
	u.batchDone = 0
	u.batchTitle = ""
	u.batchSummary = len(plans) > 0
	u.batchBooksOK, u.batchBookFails = 0, 0
	u.batchUploaded, u.batchSkipped, u.batchFailed, u.batchPublicWarn = 0, 0, 0, 0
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

func (u *ui) batchRecordSyncResult(id string, res service.SyncBookResult) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if !u.batchSummary || !u.batchIDs[id] {
		return
	}
	u.batchBooksOK++
	u.batchUploaded += res.Uploaded
	u.batchSkipped += res.Skipped
	u.batchFailed += res.Failed
	if res.PublicErr != "" {
		u.batchPublicWarn++
	}
}

func (u *ui) batchRecordSyncFailure(id string) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if u.batchSummary && u.batchIDs[id] {
		u.batchBookFails++
	}
}

// takeSyncBatchSummary returns the aggregate once per started batch.
func (u *ui) takeSyncBatchSummary() (title, message string, ok bool) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	if !u.batchSummary {
		return "", "", false
	}
	u.batchSummary = false
	notRun := u.batchInitial - u.batchBooksOK - u.batchBookFails
	if notRun < 0 {
		notRun = 0
	}
	title, message = syncBatchSummaryText(u.batchBooksOK, u.batchBookFails, notRun,
		u.batchUploaded, u.batchSkipped, u.batchFailed, u.batchPublicWarn)
	return title, message, true
}

func syncBatchSummaryText(ok, failed, notRun, uploaded, skipped, uploadFailed, publicWarn int) (string, string) {
	title := "笔记同步完成"
	if failed > 0 || uploadFailed > 0 || publicWarn > 0 || notRun > 0 {
		title = "笔记同步部分完成"
	}
	msg := fmt.Sprintf("成功 %d 本，失败 %d 本，未执行 %d 本；上传成功 %d 条，跳过 %d 条，失败 %d 条。",
		ok, failed, notRun, uploaded, skipped, uploadFailed)
	if publicWarn > 0 {
		msg += fmt.Sprintf(" 书友内容失败 %d 本。", publicWarn)
	}
	return title, msg
}

func (u *ui) emitSyncBatchSummary() {
	title, message, ok := u.takeSyncBatchSummary()
	if !ok {
		return
	}
	fyne.Do(func() {
		u.setStatus("%s：%s", title, message)
		u.notify(title, message)
	})
}

func (u *ui) batchSnapshot() (active bool, done, total int, title string) {
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	return u.batchActive, u.batchDone, u.batchTotal, u.batchTitle
}

// batchIncludes reports whether id is one of the books belonging to the
// currently running sync batch. Progress from any other job must not be
// folded into the batch count.
func (u *ui) batchIncludes(id string) bool {
	if id == "" {
		return false
	}
	u.batchMu.Lock()
	defer u.batchMu.Unlock()
	return u.batchActive && u.batchIDs[id]
}

// cancelDeletePending restores a card when a queued delete is removed before
// it starts. The files were never touched, so re-stat the known paths rather
// than leaving the optimistic "not downloaded" overlay in place.
func (u *ui) cancelDeletePending(id string) {
	delete(u.deletedIDs, id)
	delete(u.deleting, id)
	delete(u.deleteSuperseded, id)
	b := u.bookByID(id)
	if b == nil {
		return
	}
	// A failed delete can leave only one of the two paths intact. Trust the
	// filesystem, not the pre-delete catalog snapshot; otherwise a partially
	// deleted book reappears as "已入书架".
	shelfOK := shelfReady(b.Shelf)
	stagedOK := shelfReady(b.Staged)
	// Drop paths that no longer exist: keeping a stale Shelf string made later
	// job copies trust it as a local artifact (and FinishBookStatus report
	// 已入书架 with no file).
	if !shelfOK {
		b.Shelf = ""
	}
	if !stagedOK {
		b.Staged = ""
	}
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
	// A pending note mismatch still owns the status: otherwise the sheet
	// would claim the book is current while the card shows its update dot.
	if needsUpdate(b) {
		b.Status = "有更新"
	}
	if card := u.cards[id]; card != nil {
		card.book = b
		card.refreshCounts()
	}
	u.repaintBook(b)
}

func (u *ui) isClosed() bool {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	return u.closed
}

func (u *ui) jobsBusy() bool {
	u.jobsMu.Lock()
	defer u.jobsMu.Unlock()
	return u.active != nil || len(u.queued) > 0
}

func (u *ui) workerLoop() {
	defer u.workerWG.Done()
	for {
		u.jobsMu.Lock()
		if u.closed {
			// shutdown cancels only the active job and then waits on
			// workerWG. Without this check a shutdown that lands between
			// jobs (e.g. during refreshCatalogLocal after a delete) let the
			// worker dequeue and run one more job to completion, blocking
			// application exit for its full duration.
			pending := u.queued
			u.queued = nil
			u.worker = false
			u.jobsMu.Unlock()
			for _, j := range pending {
				j.cancel()
			}
			return
		}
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
		if j.failed {
			// A failed batch item must not decrement the remaining count as
			// "completed". Drop it from the batch and report the failure.
			if done, total, ok := u.batchCancelJob(j.book.BookID); ok {
				u.showBatchStep(done, total, done+1, "", "失败一本")
			} else {
				fyne.Do(u.hideProgress)
			}
		} else if done, total, ok := u.batchFinishJob(j.book.BookID); ok {
			u.showBatchStep(done, total, done, "", "已完成")
		} else {
			// A successful single-book job has no later progress frame to clear
			// the last phase fraction; hide it instead of leaving 90-98% up.
			fyne.Do(u.hideProgress)
		}

		u.jobsMu.Lock()
		u.active = nil
		closed := u.closed
		cancelRequested := j.cancelRequested
		u.jobsMu.Unlock()
		// Repaint after active is cleared: syncPending must no longer see this
		// job as running. A same-book sync still in queued keeps the busy state.
		if cancelRequested && (j.target == "download-book" || j.target == "download-book-force" || j.target == "kindle") {
			fyne.Do(func() { u.resetCanceledDownloadUI(j.book.BookID) })
		}
		u.finishJobUI(j.book.BookID, j.target)
		u.updateQueueButton()
		j.cancel()
		if cancelRequested {
			// The job may have succeeded before the cancellation landed; do
			// not leave the "正在取消" hint as the final status either way.
			u.setStatus("任务已结束：%s", j.book.Title)
			u.notify("任务已结束", fmt.Sprintf(
				"《%s》的%s已结束。", j.book.Title, jobTargetLabel(j.target)))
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
		if more && j.target == "delete-kindle" {
			u.refreshCatalogLocal()
		}
		if !more {
			u.emitSyncBatchSummary()
			// The remote scan subsumes the local disk scan; running both
			// rebuilt the grid twice per drained queue.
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
			u.setPhaseProgress(0.10, "正在准备云端投送…")
			if _, err := u.svc.SendCloud(j.ctx, b, u.phaseProgress(j, 0.10, 0.80, "上传到云端")); err != nil {
				u.jobError("云端发送失败", err)
				return
			}
			u.applyBookArtifact(b)
			u.reportCloudSendOutcome(b, nil, false)
			return
		}
		// Keep one determinate bar for the whole push. The percentage advances
		// through the stages even when the EPUB is cached or the AZW3
		// converter reports no per-chapter counter, instead of showing an
		// indeterminate spinner with no percentage.
		u.setPhaseProgress(0.02, "正在准备 EPUB…")
		if b.EPUBPath == "" {
			if _, err := u.svc.Download(j.ctx, b, u.phaseProgress(j, 0.02, 0.55)); err != nil {
				u.jobError("下载失败", err)
				return
			}
		}
		u.setPhaseProgress(0.60, "正在转换为 AZW3…")
		if err := u.svc.Convert(j.ctx, b, u.phaseProgress(j, 0.60, 0.90, "转换为 AZW3")); err != nil {
			u.jobError("转换失败", err)
			return
		}
		u.setPhaseProgress(0.98, "正在推送到 Kindle…")
		u.applyBookArtifact(b)
		u.setStatus("已推送到 Kindle：%s", b.Title)
	case "force-update":
		u.setPhaseProgress(0.02, "正在更新 EPUB…")
		if err := u.svc.ForceUpdate(j.ctx, b, u.phaseProgress(j, 0.02, 0.85, "更新 EPUB")); err != nil {
			u.jobError("强制更新失败", err)
			return
		}
		u.applyBookRefreshed(b)
		u.handleNoteConflicts(b, u.svc.NoteConflicts(b.BookID))
		u.setStatus("EPUB/AZW3 已强制更新：%s", b.Title)
	case "delete-kindle":
		if j.ctx.Err() != nil {
			u.setStatus("已取消")
			return
		}
		u.indeterminate("正在删除 Kindle 文件…")
		u.setStatus("正在删除 Kindle 文件：%s", b.Title)
		// Register the filesystem operation under jobsMu. shutdown marks the
		// UI closed under the same mutex before waiting, so it either sees
		// this delete in the wait group or prevents it from starting.
		u.jobsMu.Lock()
		if u.closed {
			u.jobsMu.Unlock()
			return
		}
		u.deleteFileWG.Add(1)
		u.jobsMu.Unlock()
		err := u.svc.DeleteKindle(b)
		u.deleteFileWG.Done()
		if err != nil {
			u.deleteFailedUI(b.BookID)
			// DeleteKindle now aggregates alias/.sdr cleanup failures, so a
			// partial delete is not a silent success. Show the detail instead
			// of a disposable notification.
			u.jobError("删除 Kindle 文件", err)
			return
		}
		u.applyKindleDeleted(b)
		u.setStatus("已删除 Kindle 文件：%s", b.Title)
		u.notifyDelete(b, nil)
	case "progress":
		u.indeterminate(fmt.Sprintf("正在同步阅读进度：%s", b.Title))
		plan, err := u.svc.PushKindleProgress(j.ctx, b, true)
		if err != nil {
			u.jobError("进度同步失败", err)
			return
		}
		u.setStatus("《%s》阅读进度已写入并校验：%d%% · 第 %d 章", b.Title, plan.Target.Progress, plan.Target.ChapterIndex+1)
	case "download-book", "download-book-force":
		if b.CloudState == model.DeliverySent {
			if j.target != "download-book-force" {
				u.jobNotifyError("封面下载", fmt.Errorf("《%s》已发送到云端；请连接 Kindle 对账，或从详情页选择覆盖重发", b.Title))
				return
			}
			// Replacing a completed cloud copy is filesystem work. Run it in
			// the worker, not the click callback, so a slow USB mount cannot
			// freeze the UI. AbandonCloudDownload keeps the old SKU in a
			// deleted ledger row.
			u.setPhaseProgress(0.01, "正在覆盖云端下载…")
			if err := u.svc.ReplaceCloudCopy(b); err != nil {
				u.jobNotifyError("覆盖云端下载失败", err)
				return
			}
		}
		u.setPhaseProgress(0.02, "正在同步笔记…")
		// Note sync is best-effort: an expired session must not block a
		// rebuild that can be produced entirely from the cached base EPUB.
		res, noteErr := u.svc.SyncBook(j.ctx, b, u.phaseProgress(j, 0.02, 0.55, "同步笔记"))
		if j.ctx.Err() != nil {
			u.jobNotifyError("下载失败", j.ctx.Err())
			return
		}
		if u.svc.RootPath() == "" {
			u.setPhaseProgress(0.60, "正在发送到 Kindle 云端…")
			if _, err := u.svc.SendCloud(j.ctx, b, u.phaseProgress(j, 0.60, 0.94, "上传到云端")); err != nil {
				if noteErr != nil {
					err = fmt.Errorf("%v；笔记同步也失败: %w", err, noteErr)
				}
				u.jobNotifyError("云端发送失败", err)
				return
			}
			u.applyBookArtifact(b)
			if noteErr == nil {
				u.applyBookSyncResult(b, res)
				u.handleNoteConflicts(b, u.svc.NoteConflicts(b.BookID))
			}
			u.reportCloudSendOutcome(b, noteErr, true)
			return
		}
		if !(shelfReady(b.Shelf) || shelfReady(b.Staged)) {
			u.setPhaseProgress(0.60, "正在准备 EPUB…")
			if _, err := u.svc.Download(j.ctx, b, u.phaseProgress(j, 0.60, 0.82)); err != nil {
				if noteErr != nil {
					err = fmt.Errorf("%v；笔记同步也失败: %w", err, noteErr)
				}
				u.jobNotifyError("下载失败", err)
				return
			}
		}
		if !(shelfReady(b.Shelf) || shelfReady(b.Staged)) {
			u.setPhaseProgress(0.86, "正在生成 AZW3…")
			var buildErr error
			if u.svc.RootPath() != "" {
				buildErr = u.svc.Convert(j.ctx, b, u.phaseProgress(j, 0.86, 0.98, "转换为 AZW3"))
			} else {
				buildErr = u.svc.PrepareKindle(j.ctx, b)
			}
			if buildErr != nil {
				u.jobNotifyError("下载失败", buildErr)
				return
			}
		}
		u.applyBookArtifact(b)
		if noteErr == nil {
			u.applyBookSyncResult(b, res)
			u.handleNoteConflicts(b, u.svc.NoteConflicts(b.BookID))
		}
		if noteErr != nil {
			u.setStatus("已下载，但笔记同步未完成：%s", b.Title)
		} else {
			u.setStatus("已下载并同步：%s", b.Title)
		}
		switch {
		case noteErr != nil:
			u.notify("下载完成", fmt.Sprintf("《%s》已下载；笔记同步未完成：%v", b.Title, noteErr))
		case res.PublicErr != "":
			u.notify("下载完成", fmt.Sprintf("《%s》已下载；书友内容拉取失败：%s", b.Title, res.PublicErr))
		default:
			u.notify("下载完成", fmt.Sprintf("《%s》已下载并同步笔记。", b.Title))
		}
	case "sync-full":
		batch := false
		if done, total, ok := u.batchStartJob(b); ok {
			batch = true
			u.showBatchStep(done, total, done+1, b.Title, "正在同步")
		} else {
			u.setPhaseProgress(0.03, "正在同步笔记与文件…")
		}
		syncProgress := progress
		if !batch {
			syncProgress = u.phaseProgress(j, 0.08, 0.80, "同步笔记")
		}
		res, err := u.svc.SyncBook(j.ctx, b, syncProgress)
		if err != nil {
			if batch {
				u.batchRecordSyncFailure(b.BookID)
			}
			j.failed = true
			u.jobError("同步失败", err)
			return
		}
		extra := ""
		if res.Rebuilt {
			extra = "；已重建 EPUB/AZW3"
		}
		u.applyBookSyncResult(b, res)
		if batch {
			u.batchRecordSyncResult(b.BookID, res)
		}
		u.handleNoteConflicts(b, u.svc.NoteConflicts(b.BookID))
		if res.PublicErr != "" {
			u.setStatus("《%s》同步完成，但书友内容拉取失败：%s", b.Title, res.PublicErr)
			if !batch {
				u.notify("同步部分完成", fmt.Sprintf("《%s》：%s", b.Title, res.PublicErr))
			}
			return
		}
		u.setStatus("《%s》同步完成：我的 %d 条 · 书友 %d 条；上传成功 %d，跳过 %d，失败 %d%s",
			b.Title, res.MyNotes, res.PublicNotes, res.Uploaded, res.Skipped, res.Failed, extra)
		if !batch {
			u.notify("同步完成", fmt.Sprintf(
				"《%s》：我的 %d 条 · 书友 %d 条；上传 %d，跳过 %d，失败 %d%s",
				b.Title, res.MyNotes, res.PublicNotes, res.Uploaded, res.Skipped, res.Failed, extra))
		}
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
		delete(u.deleting, deleted.BookID)
		delete(u.syncWarn, deleted.BookID)
		u.repaintCard(deleted.BookID)
		return
	}
	u.deletedIDs[deleted.BookID] = true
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
	b.Transport = ""
	b.CloudState = model.DeliveryDeleted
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
		// A deleted book is no longer a local target: refresh its cover
		// state immediately instead of waiting for the next catalog scan.
	}
	if u.selected != nil && u.selected.BookID == b.BookID {
		u.selectBook(b)
	}
	if u.detail != nil && u.detail.visible && u.detail.book != nil && u.detail.book.BookID == b.BookID {
		u.detail.updateChips()
	}
}

// resetCanceledDownloadUI restores the visible "not downloaded" state after
// the user cancels a download. Cached EPUB/base files may remain for a later
// retry; the card must not keep a green/downloading state for a canceled job.
func (u *ui) resetCanceledDownloadUI(id string) {
	if id == "" {
		return
	}
	b := u.bookByID(id)
	if b == nil {
		if card := u.cards[id]; card != nil {
			b = card.book
		}
	}
	if b == nil || b.Shelf != "" || shelfReady(b.Staged) {
		return
	}
	if b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryPending {
		return
	}
	b.LocalAZW3 = false
	// Keep Stale/NotesOutOfSync: cancelling a download does not make the
	// cached EPUB match WeRead. Clearing them hid a real update dot until the
	// next scan. The visible status is still "未下载" because no Kindle file
	// was produced.
	b.Status = "未下载"
	u.repaintBook(b)
	u.repaintCard(id)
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
		if b := u.bookByID(id); b != nil {
			u.repaintBook(b)
		} else {
			u.repaintCard(id)
		}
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
		b := u.bookByID(src.BookID)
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
	// Trust the worker's artifact paths. Re-statting the Kindle/staging
	// mount here ran on the Fyne UI goroutine and could freeze the window on
	// a stalled USB/FUSE mount.
	if src.LocalAZW3 || src.Shelf != "" {
		b.LocalAZW3 = true
	}
	b.Transport = src.Transport
	b.CloudSKU = src.CloudSKU
	b.CloudPath = src.CloudPath
	b.CloudState = src.CloudState
}

func (u *ui) applyBookRefreshedUI(src *model.Book) {
	b := u.bookByID(src.BookID)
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
	b.HotNotes = src.HotNotes
	b.FriendNotes = src.FriendNotes
	b.PublicNotes = src.PublicNotes
	b.LocalNotes = src.WereadNotes
	b.LocalPublicNotes = src.PublicNotes
	// The rebuild wrote these split counts into metadata; mirror them in the
	// live book or the hot/friend badges immediately show a false mismatch.
	b.LocalHotNotes, b.LocalFriendNotes = src.HotNotes, src.FriendNotes
	b.NoteCountsUnknown = false
	b.Stale = false
	b.NotesOutOfSync = false
	delete(u.syncWarn, b.BookID)
	u.finishBookStatus(b)
	// A forced update pulls fresh note text; same-count edits are invisible to
	// refreshOpenDetail's counter comparison, so advance the note generation
	// and reload the open sheet here (as applyBookSyncResult does).
	u.notesSeq.Add(1)
	u.repaintBook(b)
	if u.detail != nil && u.detail.visible {
		u.refreshOpenDetail()
	}
}

// handleNoteConflicts asks the user how to resolve cloud notes that changed
// after a local deletion. The choice applies to the whole conflict batch.
func (u *ui) handleNoteConflicts(b *model.Book, conflicts []service.NoteConflict) {
	if b == nil || len(conflicts) == 0 || u.isClosed() {
		return
	}
	var lines strings.Builder
	for i, c := range conflicts {
		if i >= 3 {
			fmt.Fprintf(&lines, "\n…另有 %d 条", len(conflicts)-3)
			break
		}
		if i > 0 {
			lines.WriteString("\n")
		}
		fmt.Fprintf(&lines, "《%s》", c.Text)
		if c.CloudNote != "" {
			fmt.Fprintf(&lines, "：%s", c.CloudNote)
		}
	}
	message := fmt.Sprintf("以下 %d 条笔记在本地删除后又被微信读书修改：\n%s\n请选择处置方式（应用于全部）：", len(conflicts), lines.String())
	// runJob executes on the worker goroutine; creating and showing a Fyne
	// dialog there mutates the overlay stack, focus manager and widget tree
	// off the Fyne thread. Marshal the whole dialog into fyne.Do.
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		confirmChoices("云端笔记已修改", message, []dialogChoice{
			{label: "保留云端修改", value: 0},
			{label: "仍删除云端", value: 1},
		}, func(choice int) {
			keepCloud := choice == 0
			keys := make([]string, 0, len(conflicts))
			for _, c := range conflicts {
				keys = append(keys, c.Key)
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				firstErr := u.svc.ResolveNoteConflicts(ctx, b, keys, keepCloud)
				fyne.Do(func() {
					if u.isClosed() {
						return
					}
					if firstErr != nil {
						u.jobNotifyError("处理云端笔记冲突失败", firstErr)
						return
					}
					if keepCloud {
						u.setStatus("已保留 %d 条云端笔记修改", len(conflicts))
						u.notify("云端笔记已保留", fmt.Sprintf("《%s》：%d 条云端修改已保留。", b.Title, len(conflicts)))
					} else {
						u.setStatus("已删除 %d 条云端笔记；下次同步会重建本地书籍", len(conflicts))
						u.notify("云端笔记已删除", fmt.Sprintf("《%s》：%d 条云端笔记已删除；下次同步会重建本地书籍。", b.Title, len(conflicts)))
					}
					u.refreshCatalog(false)
				})
			}()
		}, u.win)
	})
}

// applyBookSyncResult applies a SyncBook result even when public content was
// only partially available. The private-note side is always current; a public
// failure keeps a warning badge instead of silently showing the old sync dot.
func (u *ui) applyBookSyncResult(src *model.Book, res service.SyncBookResult) {
	if src == nil {
		return
	}
	publicErr := res.PublicErr
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		b := u.bookByID(src.BookID)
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
			b.HotNotes = src.HotNotes
			b.FriendNotes = src.FriendNotes
			b.PublicNotes = src.PublicNotes
			b.LocalPublicNotes = src.PublicNotes
			// writeNoteCounts recorded this split in the fresh build.
			b.LocalHotNotes, b.LocalFriendNotes = src.HotNotes, src.FriendNotes
			b.NoteCountsUnknown = false
			b.Stale = false
			b.NotesOutOfSync = false
			delete(u.syncWarn, b.BookID)
		} else {
			b.NotesOutOfSync = noteCountsKnown(b) &&
				(b.PublicNotes != b.LocalPublicNotes || b.WereadNotes != b.LocalNotes)
			u.syncWarn[b.BookID] = publicErr
		}
		if res.Failed > 0 {
			// Skipped is normal (already present/unmatched); a failed upload
			// is retryable and must stay visible after the status line moves on.
			msg := fmt.Sprintf("%d 条笔记上传失败", res.Failed)
			if publicErr != "" {
				msg = publicErr + "；" + msg
			}
			u.syncWarn[b.BookID] = msg
		}
		u.finishBookStatus(b)
		// Note text can change without changing its count. Advancing this
		// generation makes an open sheet reload even when all four counters
		// are unchanged.
		u.notesSeq.Add(1)
		u.repaintBook(b)
		// applyCatalog normally drives the open sheet's reload, but a sync
		// batch only refreshes the catalog when it drains (or after a delete).
		// Reload now so the sheet does not keep pre-sync notes for minutes. This
		// also restarts a load that this sequence bump just invalidated for a
		// different book, which would otherwise stay on the loading placeholder.
		if u.detail != nil && u.detail.visible {
			u.refreshOpenDetail()
		}
	})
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
	if b.Transport == model.TransportCloud && b.CloudState == model.DeliveryDownloaded &&
		!b.Stale && !b.NotesOutOfSync && noteCountsKnown(b) &&
		b.PublicNotes == b.LocalPublicNotes && b.WereadNotes == b.LocalNotes {
		b.Status = "云端待转换"
		return
	}
	if needsUpdate(b) {
		b.Status = "有更新"
		return
	}
	switch {
	case b.Shelf != "":
		b.Status = "已入书架"
	case b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryPending:
		b.Status = "已发送云端"
	case b.CloudState == model.DeliveryDownloaded && b.Transport == model.TransportCloud:
		b.Status = "云端已下载"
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

// jobNotifyError reports a background action failure through the notification
// area instead of a blocking dialog; the status bar keeps the detail.
func (u *ui) jobNotifyError(prefix string, err error) {
	fyne.Do(u.hideProgress)
	if errors.Is(err, context.Canceled) {
		u.setStatus("已取消")
		return
	}
	msg := prefix + "：" + err.Error()
	u.setStatus("%s", msg)
	u.notify(prefix, msg)
}

func (u *ui) jobError(prefix string, err error) {
	// A cancelled/failed job must not leave a frozen determinate bar under
	// the terminal status.
	fyne.Do(u.hideProgress)
	if errors.Is(err, context.Canceled) {
		u.setStatus("已取消")
		return
	}
	msg := prefix + "：" + err.Error()
	u.setStatus("%s", msg)
	fyne.Do(func() { showErrorDialog(fmt.Errorf("%s", msg), u.win) })
}

// confirmCancelJob uses explicit action labels: the old generic 取消/确定
// dialog made 取消 (dismiss) look like the button that cancels the download.
func (u *ui) confirmCancelJob(title string, onConfirm func()) {
	label := widget.NewLabel(fmt.Sprintf("《%s》正在处理，确定取消？", title))
	label.Wrapping = fyne.TextWrapWord
	dialog.NewCustomConfirm("取消任务", "取消下载", "继续下载", label, func(ok bool) {
		if ok && onConfirm != nil {
			onConfirm()
		}
	}, u.win).Show()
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
						u.showBatchStep(done, total, done, "", "已取消一本")
					}
				}
				if j.target == "download-book" || j.target == "download-book-force" || j.target == "kindle" {
					u.resetCanceledDownloadUI(b.BookID)
				}
				u.repaintCard(b.BookID)
			}
			u.updateQueueButton()
			u.setStatus("已从队列移除：%s（队列剩 %d 项）", b.Title, remaining)
			u.notify("已移除任务", fmt.Sprintf("《%s》的%s已从队列移除。", b.Title, jobTargetLabel(target)))
			u.selectBook(b)
			return true
		}
	}
	active := u.active
	u.jobsMu.Unlock()
	if active != nil && active.book.BookID == b.BookID && active.target == target {
		if active.target == "delete-kindle" {
			// DeleteKindle owns the filesystem until it returns and does not
			// accept a context. Offering cancel would only flip the badge
			// while the deletion keeps running.
			u.setStatus("《%s》正在删除，无法取消", b.Title)
			return true
		}
		u.confirmCancelJob(b.Title, func() {
			if !u.requestCancel(active) {
				// The job finished while the confirmation was open. Cancelling
				// its context here would leave a stale "正在取消" status.
				u.setStatus("任务已结束：%s", b.Title)
				u.updateQueueButton()
				return
			}
			u.setStatus("正在取消：%s…", b.Title)
			u.updateQueueButton()
		})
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
	confirmDialog("删除 Kindle 文件",
		fmt.Sprintf("将删除《%s》：\n"+
			"· Kindle 上的 AZW3 与 .sdr（Kindle 阅读进度）\n"+
			"· 本地离线副本\n"+
			"· 之前生成的“读书笔记”书文件\n\n"+
			"不会删除微信读书云端的划线、笔记和阅读进度，也不会清除应用内的笔记记录；之后可重新下载或同步生成。",
			b.Title),
		func(ok bool) {
			if ok {
				// Confirmation is the commit point: start the removal now.
				// Edit mode stays active so the other downloadable books keep
				// shaking until the user presses 完成.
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
	// The detail sheet is about to describe a file that is being removed.
	// Retract it before the optimistic delete paint so the grid stays visible.
	u.hideBookDetail()
	u.deletedIDs[b.BookID] = true
	u.deleteSuperseded[b.BookID] = false
	u.deleting[b.BookID] = true
	u.paintDeletePending(b)
	// Invalidate any catalog scan that started before the delete. It can still
	// carry the old Shelf path and would otherwise resurrect the green cover.
	u.catalogGen.Add(1)
	// The invalidated refresh callback returns without its normal busy cleanup.
	// Only clear that state when no worker job owns the progress bar: an
	// indeterminate job has no later frame to bring its spinner back.
	u.jobsMu.Lock()
	otherJobActive := u.active != nil
	u.jobsMu.Unlock()
	if !otherJobActive {
		u.hideProgress()
		u.setBusy(false)
	}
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
	go u.runDelete(&work)
}

func (u *ui) runDelete(b *model.Book) {
	defer u.deleteWG.Done()
	err := u.svc.DeleteKindle(b)
	u.deleteFileWG.Done()
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		if err != nil {
			delete(u.deletedIDs, b.BookID)
			delete(u.deleting, b.BookID)
			if u.deleteSuperseded[b.BookID] {
				delete(u.deleteSuperseded, b.BookID)
				u.repaintCard(b.BookID)
				return
			}
			// DeleteKindle may have removed some files before failing, so
			// re-derive the download state from disk instead of trusting the
			// pre-delete snapshot.
			u.cancelDeletePending(b.BookID)
			u.jobError("删除 Kindle 文件", err)
			return
		}
		u.applyKindleDeletedUI(b)
		u.setStatus("已删除 Kindle 文件：%s", b.Title)
		u.notifyDelete(b, nil)
	})
}

// deleteFailedUI restores the real on-disk state after a worker-side delete
// error. DeleteKindle may have removed only some files, so the optimistic
// "not downloaded" overlay must be replaced by a fresh stat.
func (u *ui) deleteFailedUI(id string) {
	fyne.Do(func() {
		if u.isClosed() {
			return
		}
		u.cancelDeletePending(id)
	})
}

// downloadBook is the detail-page download action: sync the notes first so
// the annotated build carries both public and personal notes, then download
// (or reuse) the base EPUB, rebuild the AZW3, and push it to the Kindle.
func (u *ui) downloadBook(b *model.Book) {
	if b == nil {
		return
	}
	if u.deleting[b.BookID] {
		u.setStatus("《%s》正在删除中，请稍候", b.Title)
		return
	}
	if u.downloadPending(b.BookID) {
		u.setStatus("《%s》正在下载中，请稍候", b.Title)
		return
	}
	// A Pending cloud row may be stale (crash between the pending ledger write
	// and the send result). Do not block the only retry path here: SendCloud
	// re-checks the row and either retries the exact bytes, repairs from the
	// reconcile marker, or fails closed with an actionable error.
	if u.svc.RootPath() == "" && !u.svc.CloudAuthorized() {
		u.setStatus("Kindle 未连接；请先完成 Kindle 云端授权")
		u.showCloudAuth()
		return
	}
	if u.svc.RootPath() == "" && u.svc.CloudTarget() == "" {
		// Authorized without a saved device: running the whole note sync and
		// rebuild first would only end in SendCloud's late "未设置设备" error.
		u.setStatus("Kindle 未连接；请先选择云端投送设备")
		u.showCloudSettings()
		return
	}
	u.selectBook(b)
	if b.CloudState == model.DeliverySent {
		// D3: sent means Amazon already accepted the upload. Do not silently
		// abandon that SKU; require an explicit replacement decision. The old
		// SKU stays in the ledger's deleted row for later cleanup.
		confirmDialog("覆盖云端投送",
			fmt.Sprintf("《%s》已发送到 Kindle 云端。\n强制重发可能让设备上出现两份文档；旧 SKU 会保留在投递账本中。\n仍要覆盖重发吗？", b.Title),
			func(ok bool) {
				if !ok {
					return
				}
				u.enqueueFront(b, "download-book-force", "正在覆盖云端投送…")
			}, u.win)
		return
	}
	if len(b.NewNotes) > 0 {
		confirmDialog("上传 Kindle 笔记",
			fmt.Sprintf("《%s》检测到 %d 条 Kindle 笔记尚未上传到微信读书。\n下载会先上传这些笔记，继续吗？", b.Title, len(b.NewNotes)),
			func(ok bool) {
				if ok {
					u.enqueueFront(b, "download-book", "正在下载并同步笔记…")
				}
			}, u.win)
		return
	}
	u.enqueueFront(b, "download-book", "正在下载并同步笔记…")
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
	// This is an explicit click, so a stat is acceptable. It also catches a
	// file removed outside InkBridge (Finder/Explorer or another sync tool);
	// trusting the cached LocalAZW3 would offer "delete" for a missing book.
	if b.LocalAZW3 && shelfReady(b.Shelf) {
		u.confirmDeleteKindle(b)
		return
	}
	if b.CloudState == model.DeliveryPending || b.CloudState == model.DeliverySent {
		u.setStatus("《%s》已发送到 Kindle 云端，等待 Wi-Fi 下载；插入 USB 后会自动合并", b.Title)
		return
	}
	if u.toggleJob(b, "kindle") {
		return
	}
	if u.downloadPending(b.BookID) {
		u.setStatus("《%s》正在下载中，请稍候", b.Title)
		return
	}
	if u.svc.RootPath() == "" {
		if !u.svc.CloudAuthorized() {
			u.setStatus("Kindle 未连接；请先完成 Kindle 云端授权")
			u.showCloudAuth()
			return
		}
		if u.svc.CloudTarget() == "" {
			u.setStatus("Kindle 未连接；请先选择云端投送设备")
			u.showCloudSettings()
			return
		}
		u.enqueue(b, "kindle", "Kindle 未连接，正在发送到云端…")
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
		showInformation("微信读书未登录", "同步笔记需要先扫码登录。", u.win)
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
	if u.syncWarn[b.BookID] != "" {
		// The warning dot means the public pull failed; force-update ignores
		// that error, so retry through the full sync path instead.
		u.enqueueFront(b, "sync-full", "正在重试书友内容同步…")
		return
	}
	if b.NotesOutOfSync || len(b.NewNotes) > 0 {
		// NewNotes (Kindle clippings) are upload-only work that ForceUpdate
		// never performs; route them through the full sync like the toolbar
		// action so the cover dot can actually clear.
		confirmDialog("同步笔记并重建",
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
		showInformation("微信读书未登录", "请先扫码登录，再同步笔记。", u.win)
		u.showLogin()
		return
	}
	plans := syncQueue(u.catalog)
	if len(plans) == 0 {
		u.setStatus("所有书的笔记和文件都已同步")
		return
	}
	var names []string
	downloads, uploads, both, uploadEstimate := 0, 0, 0, 0
	for i, p := range plans {
		switch p.direction {
		case syncDownload:
			downloads++
		case syncUpload:
			uploads++
		case syncBoth:
			both++
		}
		if p.direction == syncUpload || p.direction == syncBoth {
			n := len(p.book.NewNotes)
			if noteCountsKnown(p.book) && p.book.LocalNotes > p.book.WereadNotes {
				n += p.book.LocalNotes - p.book.WereadNotes
			}
			uploadEstimate += n
		}
		if i == 5 {
			names = append(names, fmt.Sprintf("等 %d 本", len(plans)-i))
			break
		}
		names = append(names, fmt.Sprintf("《%s》%s", p.book.Title, p.direction))
	}
	msg := fmt.Sprintf(
		"将同步 %d 本已下载且需要更新的书：下载（只拉云端）%d 本 · 上传（只补传本地）%d 本 · 双向 %d 本。\n"+
			"预计最多上传 %d 条本地笔记（云端已有的会跳过，实际以逐条比对为准）；云端笔记/书友内容按实际返回拉取。有变化的书会重建 EPUB/AZW3。\n\n%s\n\n"+
			"公开书友内容只下载；我的笔记只上传云端没有的部分。",
		len(plans), downloads, uploads, both, uploadEstimate, strings.Join(names, "、"))
	confirmDialog(fmt.Sprintf("笔记同步（%d 本）", len(plans)), msg, func(ok bool) {
		if !ok {
			return
		}
		u.startSyncBatch(plans)
		u.showBatchStep(0, len(plans), 1, "", "准备同步")
		for _, p := range plans {
			u.enqueue(p.book, "sync-full", "正在排队同步："+p.book.Title)
		}
	}, u.win)
}

func (u *ui) pushSelectedProgress() {
	b := u.selected
	if b == nil {
		return
	}
	if !u.svc.HasSession() {
		showInformation("微信读书未登录", "同步阅读进度需要先扫码登录。", u.win)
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
	// The plan goroutine reads Shelf/EPUBPath/CacheDir; UI job-result handlers
	// mutate those fields on the live catalog pointer, so hand it a copy.
	snap := *b
	go func() {
		plan, err := u.svc.KindleProgressPlan(context.Background(), &snap)
		fyne.Do(func() {
			u.jobsMu.Lock()
			if u.progressPlanning == b.BookID {
				u.progressPlanning = ""
			}
			u.jobsMu.Unlock()
			if err != nil {
				u.setStatus("读取阅读进度失败: %s", err)
				showErrorDialog(err, u.win)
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
					showInformation("进度已同步", "微信读书云端进度已与 Kindle 当前位置一致。", u.win)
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
					showInformation("需要确认", "请先勾选“我确认覆盖微信读书云端阅读位置”。", u.win)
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
	download := b.Stale || b.NotesOutOfSync ||
		(b.Transport == model.TransportCloud && b.CloudState == model.DeliveryDownloaded)
	upload := len(b.NewNotes) > 0
	if noteCountsKnown(b) {
		download = download || b.PublicNotes != b.LocalPublicNotes || b.WereadNotes > b.LocalNotes
		upload = upload || b.WereadNotes < b.LocalNotes
	}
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
	for _, c := range []*chip{u.loginChip, u.customLogin} {
		if c != nil {
			c.SetAvatarImage(img)
		}
	}
}

func (u *ui) loadAvatar() {
	if !u.svc.HasSession() {
		u.setAvatar(nil)
		return
	}
	// A slow profile/avatar fetch must not overwrite a newer account's
	// identity if the user logs out and signs in again meanwhile.
	account := u.svc.AccountVID()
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
			if !u.svc.HasSession() || u.svc.AccountVID() != account {
				return
			}
			u.profileName = profile.Name
			u.setAvatar(img)
		})
	}()
}

func (u *ui) showAccountMenu() {
	if u.jobsBusy() {
		// Changing credentials while work is queued would make those jobs
		// write into the new account's cache.
		u.setStatus("任务进行中，完成后再切换账号")
		return
	}
	if !u.svc.HasSession() {
		u.showLogin()
		return
	}
	name := u.profileName
	if name == "" {
		name = "微信读书账户"
	}
	nameLabel := widget.NewLabel(name)
	nameLabel.TextStyle = fyne.TextStyle{Bold: true}
	nameLabel.SizeName = theme.SizeNameSubHeadingText
	statusLabel := widget.NewLabel("已连接 · 微信读书")
	statusLabel.Importance = widget.LowImportance
	statusLabel.SizeName = theme.SizeNameCaptionText
	avatar := canvas.NewImageFromResource(statusIcon("weread", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}))
	avatar.FillMode = canvas.ImageFillContain
	avatar.SetMinSize(fyne.NewSize(48, 48))
	avatar.CornerRadius = 24
	if u.loginChip != nil && u.loginChip.icon != nil {
		if u.loginChip.icon.Image != nil {
			avatar.Resource = nil
			avatar.Image = u.loginChip.icon.Image
		} else if u.loginChip.icon.Resource != nil {
			avatar.Resource = u.loginChip.icon.Resource
		}
	}
	avatarBox := container.NewGridWrap(fyne.NewSize(56, 56),
		container.NewStack(canvas.NewCircle(hex("#0b3a5b")), container.NewCenter(avatar)))
	header := container.NewBorder(nil, nil, avatarBox, nil,
		vCenter(container.NewVBox(nameLabel, statusLabel)))

	accountID := u.svc.AccountVID()
	if accountID == "local" || accountID == "" {
		accountID = "本机账号"
	}
	localBooks := 0
	for _, b := range u.catalog {
		if b != nil && b.LocalAZW3 {
			localBooks++
		}
	}
	accountInfo := cloudPanel(container.NewVBox(
		sectionTitle(theme.AccountIcon(), "账户信息"),
		cloudInfoRow(theme.AccountIcon(), widget.NewLabel("账号 ID："+accountID)),
		cloudInfoRow(theme.InfoIcon(), widget.NewLabel(fmt.Sprintf("本地已下载：%d 本", localBooks))),
		cloudInfoRow(theme.InfoIcon(), widget.NewLabel("登出只清除登录态；本地书、笔记和进度会保留")),
	))

	var dlg *dialog.CustomDialog
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	closeBtn.Importance = widget.LowImportance
	refresh := widget.NewButtonWithIcon("重新扫码登录", theme.LoginIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
		u.onLogin()
	})
	refresh.Importance = widget.HighImportance
	logout := widget.NewButtonWithIcon("登出", theme.LogoutIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
		confirmDialog("退出微信读书？", "本机缓存的书、笔记和阅读进度会保留；下次启动需要重新扫码登录。", func(ok bool) {
			if !ok {
				return
			}
			if u.jobsBusy() {
				u.setStatus("任务进行中，完成后再登出")
				return
			}
			if err := u.svc.Logout(); err != nil {
				showErrorDialog(err, u.win)
				return
			}
			u.profileName = ""
			u.setAvatar(nil)
			u.updateLoginChip()
			u.showLogin()
		}, u.win)
	})
	logout.Importance = widget.DangerImportance
	u.accountLogout = logout
	actions := container.NewGridWithColumns(2, refresh, logout)
	accent := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	accent.SetMinSize(fyne.NewSize(1, 3))
	top := container.NewBorder(nil, nil, nil, closeBtn,
		accountHeader("微信读书", "账号与登录状态"))
	content := container.NewPadded(container.NewVBox(
		accent,
		top,
		header,
		accountInfo,
		actions,
	))
	dlg = dialog.NewCustomWithoutButtons("", content, u.win)
	dlg.Resize(fyne.NewSize(560, 430))
	dlg.Show()
}

// ------------------------------------------------------------------- login

func (u *ui) onLogin() {
	if u.jobsBusy() {
		u.setStatus("任务进行中，完成后再重新登录")
		return
	}
	if u.svc.HasSession() {
		confirmDialog("重新登录", "当前已登录。重新扫码登录？", func(ok bool) {
			if ok {
				u.showLogin()
			}
		}, u.win)
		return
	}
	u.showLogin()
}

func accountHeader(title, subtitle string) fyne.CanvasObject {
	iconBg := canvas.NewRectangle(hex("#0b3a5b"))
	iconBg.CornerRadius = 14
	icon := canvas.NewImageFromResource(statusIcon("weread", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}))
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(34, 34))
	iconBox := container.NewGridWrap(fyne.NewSize(56, 56),
		container.NewStack(iconBg, container.NewCenter(icon)))
	t := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.SizeName = theme.SizeNameHeadingText
	s := widget.NewLabel(subtitle)
	s.Wrapping = fyne.TextWrapWord
	s.Importance = widget.LowImportance
	return container.NewBorder(nil, nil, iconBox, nil, container.NewVBox(t, s))
}

func (u *ui) showLogin() {
	if u.jobsBusy() {
		// A queued job still belongs to the current credentials. Logging out
		// or re-authenticating underneath it would corrupt account scoping.
		u.setStatus("任务进行中，完成后再重新登录")
		return
	}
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
	if u.guide != nil {
		// Pause after the QR surface is visible; detail.hide can synchronously
		// resume the tour when animations are disabled.
		u.guide.Pause()
	}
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
						if u.guide != nil {
							u.guide.Resume()
						}
						u.maybeStartGuide()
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

// cancelLogin is shared by the visible cancel button and Esc.
func (u *ui) cancelLogin() {
	u.loginMu.Lock()
	login := u.login
	u.login = nil
	u.loginActive = false
	u.loginMu.Unlock()
	if login != nil {
		login.Stop()
	}
	if u.loginOverlay != nil {
		u.loginOverlay.Hide()
	}
	if u.catalogView != nil {
		u.catalogView.Show()
	}
	// First run has no catalog scan before showLogin, so an overlay-only
	// cancel left the page blank (and hid the empty-state label). Render
	// what we have immediately, then rescan local/remote according to the
	// surviving session.
	u.renderCatalog()
	u.refreshCatalog(u.svc.HasSession())
	u.updateLoginChip()
	u.selectBook(u.selected)
	u.setStatus("已取消登录")
	if u.guide != nil {
		u.guide.Resume()
	}
}

// localizeLoginError maps terminal messages from the go-weread dependency to
// user-facing Chinese. Unknown technical errors pass through unchanged.
func localizeLoginError(msg string) string {
	switch {
	case strings.Contains(msg, "QR expired"):
		return "二维码已过期"
	case strings.Contains(msg, "QR login declined"):
		return "已在微信中取消登录"
	default:
		return msg
	}
}

func (u *ui) loginFailed(detail string) {
	u.loginMu.Lock()
	u.loginActive = false
	u.login = nil
	u.loginMu.Unlock()
	api := service.WeReadAPIDisabled(detail)
	msg := strings.TrimSpace(localizeLoginError(detail))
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
			if u.guide != nil {
				u.guide.Resume()
			}
			u.catalogView.Show()
			if u.detailBtn != nil {
				u.detailBtn.Enable()
			}
			u.updateLoginChip()
			u.setStatus("重新登录失败，仍使用原登录态：%s", msg)
			if api {
				showInformation("微信读书 API 未开启", service.WeReadAPIHelp, u.win)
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
			showInformation("微信读书 API 未开启", service.WeReadAPIHelp, u.win)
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
	// One shared loop drives every platform. FindPartition is in-process on
	// Windows and macOS and forks lsblk only on Linux; five seconds is plenty
	// for a cable event. Event backends (WM_DEVICECHANGE, fsnotify, udev) were
	// considered and deferred: they cannot be runtime-tested on Windows here,
	// miss mount-over-existing changes, and still need this poll as fallback.
	ticker := time.NewTicker(5 * time.Second)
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
				fyne.Do(func() {
					u.updateDeviceChip()
					// SetRoot reloads the session from the settings path that
					// was on the now-unmounted Kindle; the login chip must not
					// keep advertising a session the service just dropped.
					u.updateLoginChip()
				})
				u.setStatus("Kindle 已断开，切换到本地缓存")
				u.refreshCatalog(false)
			}
			continue
		}
		mount, ok := u.svc.KindleMountPoint()
		if !ok {
			// The disconnected chip is usually already painted; do not re-set it
			// and restart its blink every tick. A failed mount or an unplugged
			// device during mount leaves the chip in busy/error state, so reset
			// it once here instead of leaving "挂载失败" forever.
			u.jobsMu.Lock()
			u.mountRetry = time.Time{}
			u.jobsMu.Unlock()
			fyne.Do(func() {
				if u.kindleChip != nil && u.kindleChip.state != chipOff {
					u.updateDeviceChip()
				}
			})
			continue
		}
		if mount != "" {
			root := strings.TrimRight(mount, `/\`)
			if _, err := os.Stat(filepath.Join(root, "documents")); err != nil {
				continue
			}
			u.svc.AttachKindle(root, false)
			fyne.Do(func() {
				u.updateDeviceChip()
				// AttachKindle can merge the local account into a logged-in
				// one. Refresh the chip and catalog scope before the scan.
				u.updateLoginChip()
				u.refreshAccountIfChanged()
			})
			// Connection is already visible in the status bar and the Kindle
			// icon; do not pop a dialog with the mount path.
			u.setStatus("已连接 Kindle：%s", root)
			u.refreshCatalog(true)
			continue
		}
		u.jobsMu.Lock()
		mounting := u.mounting
		backoff := time.Now().Before(u.mountRetry)
		startMount := !mounting && !backoff && !u.closed
		if startMount {
			u.mounting = true
			// Register under jobsMu so shutdown's workerWG.Wait covers this
			// mount instead of racing AttachKindle against svc.Close.
			u.workerWG.Add(1)
		}
		u.jobsMu.Unlock()
		if !startMount {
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
			defer u.workerWG.Done()
			root, mounted, err := u.svc.MountKindle()
			if u.isClosed() {
				// Quitting: never publish a mount into the closed App, and
				// release a volume this attempt mounted so it is not left
				// mounted after exit.
				if err == nil && mounted {
					u.svc.UnmountKindle(root)
				}
				return
			}
			fyne.Do(func() {
				u.jobsMu.Lock()
				u.mounting = false
				warn := !u.mountWarn
				if warn {
					u.mountWarn = true
				}
				if err != nil {
					// Do not retry a failed mount every tick; a stuck mount
					// can otherwise spawn a sudo attempt every few seconds.
					u.mountRetry = time.Now().Add(30 * time.Second)
				} else {
					u.mountRetry = time.Time{}
				}
				u.jobsMu.Unlock()
				if err != nil {
					tone := statusTone(chipError, u.dark)
					u.kindleChip.SetStatus("Kindle 挂载失败", tone, chipError)
					if u.customKindle != nil {
						u.customKindle.SetStatus("Kindle 挂载失败", tone, chipError)
					}
					if warn {
						// Background mounts run sudo -n only; when a password
						// is required the user needs an actionable hint.
						showErrorDialog(fmt.Errorf("挂载 Kindle 失败：%w；请手动挂载后重试", err), u.win)
					}
					u.setStatus("挂载 Kindle 失败: %s", err)
					return
				}
				u.svc.AttachKindle(root, mounted)
				u.jobsMu.Lock()
				u.mountWarn = false
				u.jobsMu.Unlock()
				u.updateDeviceChip()
				u.updateLoginChip()
				u.refreshAccountIfChanged()
				u.setStatus("已连接 Kindle：%s", root)
				u.refreshCatalog(true)
			})
		}()
	}
}

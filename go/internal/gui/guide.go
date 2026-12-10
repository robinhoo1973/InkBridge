package gui

import (
	"fmt"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	guideVersion     = 3
	guidePrefKey     = "guideVersion"
	guideCardWidth   = float32(420)
	guideWatchPeriod = 250 * time.Millisecond
	guidePulsePeriod = 800 * time.Millisecond

	// Legend cells share one fixed grid: a 40px icon pedestal, one 18px
	// caption line, and a 6px gap. A row centers its cells, so 4-item and
	// 3-item groups keep their own column axes without stretched gaps.
	guideLegendCellWidth  = float32(90)
	guideLegendCellGap    = float32(6)
	guideLegendIconHeight = float32(40)
	guideLegendTextHeight = float32(18)
	guideLegendRowHeight  = float32(62)
	guideLegendTallHeight = float32(84)
)

// guideStep is one coach-mark stop. target is resolved lazily so the tour can
// follow the active (legacy or custom) titlebar and skip a missing element.
// legend optionally renders simulated controls so a step can explain every
// state even when the live control is currently in only one state.
type guideStep struct {
	title, body string
	cardHeight  float32
	target      func(*ui) fyne.CanvasObject
	legend      func(*ui) fyne.CanvasObject
}

func (u *ui) guideSteps() []guideStep {
	return []guideStep{
		{
			title:      "Kindle 连接",
			cardHeight: 360,
			body:       "标题栏图标显示 USB 与 Kindle 云端状态；下方图例列出全部状态。",
			target:     func(u *ui) fyne.CanvasObject { return u.activeKindleChip() },
			legend:     func(u *ui) fyne.CanvasObject { return guideKindleLegend(u) },
		},
		{
			title:      "微信读书账号",
			cardHeight: 235,
			body:       "点击标题栏左侧的微信读书头像，打开账号面板：查看登录状态、本地已下载数量与笔记缓存，也可以切换账号或退出登录。",
			target:     func(u *ui) fyne.CanvasObject { return u.activeLoginChip() },
		},
		{
			title:      "Kindle 云端",
			cardHeight: 235,
			body:       "点击云朵图标打开 Kindle 云端设置：连接 Amazon 账号、选择发送设备，并查看云端投送与去重状态。",
			target:     func(u *ui) fyne.CanvasObject { return u.activeCloudChip() },
		},
		{
			title:      "Kindle USB",
			cardHeight: 250,
			body:       "点击阅读器图标打开 USB 信息：查看挂载路径、可用空间与已投送书目。未连接时会提示插入 Kindle 并重试。",
			target:     func(u *ui) fyne.CanvasObject { return u.activeKindleChip() },
		},
		{
			title:      "书目封面",
			cardHeight: 210,
			body:       "封面显示书影和本地状态。试一试：单击高亮封面打开详情页；引导会自动暂停，关闭详情后继续。",
			target:     func(u *ui) fyne.CanvasObject { return u.guideCoverTarget() },
		},
		{
			title:      "书名与全名",
			cardHeight: 210,
			body:       "书名只显示一行，超出部分省略。试一试：把鼠标停在书名上，完整书名会横向滚动；移开后恢复。",
			target:     func(u *ui) fyne.CanvasObject { return u.guideTitleTarget() },
		},
		{
			title:      "三个数字",
			cardHeight: 260,
			body:       "热=热门划线，友=书友想法，我=我的笔记；万/亿是缩写。数字右上角红点表示云端与本地计数不一致。",
			target:     func(u *ui) fyne.CanvasObject { return u.guideCountsTarget() },
			legend:     func(u *ui) fyne.CanvasObject { return guideCountsLegend(u) },
		},
		{
			title:      "阅读进度",
			cardHeight: 235,
			body:       "只显示微信读书与 Kindle 本地中较大的进度：蓝色=已读，灰色=未读；两边都是 0 时整条隐藏。",
			target:     func(u *ui) fyne.CanvasObject { return u.guideProgressTarget() },
			legend:     func(u *ui) fyne.CanvasObject { return guideProgressLegend(u) },
		},
		{
			title:      "封面角标",
			cardHeight: 400,
			body:       "封面右上角显示下载与同步状态，右下角显示投送方式；下方图例列出全部标记。",
			target:     func(u *ui) fyne.CanvasObject { return u.guideBadgeTarget() },
			legend:     func(u *ui) fyne.CanvasObject { return guideBadgeLegend(u) },
		},
		{
			title:      "右下角操作",
			cardHeight: 300,
			body:       "下载队列查看/取消任务；同步进度把所选书的 Kindle 进度写回微信读书；查看详情打开所选书目。后两者需先选中一本书。",
			target:     func(u *ui) fyne.CanvasObject { return u.statusActions },
			legend:     func(u *ui) fyne.CanvasObject { return guideStatusLegend() },
		},
		{
			title:      "刷新书库",
			cardHeight: 210,
			body:       "重新扫描微信读书书架并更新书目状态。下载或同步进行中时刷新会暂时停用，避免打断正在写入的任务。",
			target:     func(u *ui) fyne.CanvasObject { return u.refreshBtn },
		},
		{
			title:      "系统托盘",
			cardHeight: 330,
			body:       "关闭主窗口后，下载、USB 轮询与登录仍在后台运行。右键托盘图标可重新显示窗口、打开使用引导、修改应用设置（含开机自启动）或退出应用。",
			// Without a tray, closing the window quits (handleClose), so this
			// step's promise is false and its target would be misleading.
			target: func(u *ui) fyne.CanvasObject {
				if u == nil || !u.trayReady {
					return nil
				}
				return u.statusActions
			},
			legend: func(u *ui) fyne.CanvasObject { return guideTrayLegend() },
		},
		{
			title:      "笔记同步",
			cardHeight: 210,
			body:       "检查整个书架，只同步已下载且需要更新的书；连接 USB 时同时读取 Kindle 划线和笔记。",
			target:     func(u *ui) fyne.CanvasObject { return u.notesBtn },
		},
	}
}

func (u *ui) inCatalogViewport(obj fyne.CanvasObject) bool {
	if u == nil || obj == nil || u.catalogScroll == nil {
		return false
	}
	origin, ok := u.objectPosition(u.catalogScroll)
	if !ok {
		return false
	}
	viewport := u.catalogScroll.Size()
	if viewport.Width <= 0 || viewport.Height <= 0 {
		return false
	}
	pos, ok := u.objectPosition(obj)
	if !ok {
		return false
	}
	size := obj.Size()
	if size.Width <= 0 || size.Height <= 0 {
		size = obj.MinSize()
	}
	return pos.X >= origin.X && pos.Y >= origin.Y &&
		pos.X+size.Width <= origin.X+viewport.Width &&
		pos.Y+size.Height <= origin.Y+viewport.Height
}

func (u *ui) firstVisibleCard() *bookCard {
	if u == nil {
		return nil
	}
	for _, b := range u.gridBooks {
		if b == nil {
			continue
		}
		card := u.cards[b.BookID]
		if card == nil || card.cover == nil || !card.cover.Visible() {
			continue
		}
		if u.inCatalogViewport(card.cover) {
			return card
		}
	}
	return nil
}

func (u *ui) guideCoverTarget() fyne.CanvasObject {
	if c := u.firstVisibleCard(); c != nil {
		return c.cover
	}
	return nil
}

func (u *ui) guideTitleTarget() fyne.CanvasObject {
	c := u.firstVisibleCard()
	if c == nil {
		return nil
	}
	if c.titleLine1 != nil && c.titleLine1.Visible() {
		return c.titleLine1
	}
	if c.title != nil && c.title.Visible() {
		return c.title
	}
	return c.cover
}

func (u *ui) guideCountsTarget() fyne.CanvasObject {
	c := u.firstVisibleCard()
	if c == nil {
		return nil
	}
	if c.actions != nil && c.actions.Visible() {
		return c.actions
	}
	if c.hotCount != nil && c.hotCount.Visible() {
		return c.hotCount
	}
	return c.cover
}

func (u *ui) guideProgressTarget() fyne.CanvasObject {
	// Find the first card whose progress bar is actually on screen. The
	// first card often has no progress, and anchoring that card would blink
	// its cover instead of a progress bar.
	for _, b := range u.gridBooks {
		if b == nil {
			continue
		}
		c := u.cards[b.BookID]
		if c == nil || c.progressBars == nil || !c.progressBars.Visible() {
			continue
		}
		if u.inCatalogViewport(c.progressBars) {
			return c.progressBars
		}
	}
	if c := u.firstVisibleCard(); c != nil {
		return c.cover
	}
	return nil
}

func (u *ui) guideBadgeTarget() fyne.CanvasObject {
	if target := u.firstDownloadTarget(); target != nil {
		return target
	}
	return u.guideCoverTarget()
}

func (u *ui) firstDownloadTarget() fyne.CanvasObject {
	if u == nil {
		return nil
	}
	for _, b := range u.gridBooks {
		if b == nil {
			continue
		}
		card := u.cards[b.BookID]
		if card == nil || card.download == nil || !card.download.Visible() {
			continue
		}
		if u.inCatalogViewport(card.download) {
			return card.download
		}
	}
	return nil
}

func (u *ui) customTitlebarActive() bool {
	if u == nil || u.titleHost == nil || u.customTitle == nil || len(u.titleHost.Objects) == 0 {
		return false
	}
	return u.titleHost.Objects[0] == u.customTitle
}

func (u *ui) activeChip(custom, legacy *chip) fyne.CanvasObject {
	if u.customTitlebarActive() && custom != nil {
		return custom
	}
	return legacy
}

func (u *ui) activeKindleChip() fyne.CanvasObject {
	return u.activeChip(u.customKindle, u.kindleChip)
}

func (u *ui) activeLoginChip() fyne.CanvasObject {
	return u.activeChip(u.customLogin, u.loginChip)
}

func (u *ui) activeCloudChip() fyne.CanvasObject {
	return u.activeChip(u.customCloud, u.cloudChip)
}

func (u *ui) guideSeen() bool {
	if u == nil || u.app == nil {
		return true
	}
	return u.app.Preferences().Int(guidePrefKey) >= guideVersion
}

func (u *ui) noteGuideSeen() {
	if u != nil && u.app != nil {
		u.app.Preferences().SetInt(guidePrefKey, guideVersion)
	}
}

func (u *ui) maybeStartGuide() {
	if u == nil || u.guide == nil || !u.guideArmed.Load() || u.guideSeen() {
		return
	}
	if u.guide.paused {
		return
	}
	if u.isClosed() || !u.catalogScanned.Load() || u.refreshing.Load() {
		return
	}
	if u.svc == nil || !u.svc.HasSession() {
		return
	}
	if u.loginOverlay != nil && u.loginOverlay.Visible() {
		return
	}
	if u.detail != nil && (u.detail.visible || (u.detail.surface != nil && u.detail.surface.Visible())) {
		return
	}
	if u.win != nil && u.win.Canvas() != nil && u.win.Canvas().Overlays().Top() != nil {
		return
	}
	// The plan locks visible targets at Start. Covers load asynchronously, so
	// starting before the first cover lands silently drops all card steps.
	// Wait for one visible card; after four seconds start the reduced tour if
	// no cover ever arrives.
	if !u.guideForceStart.Load() && len(u.catalog) > 0 && u.firstVisibleCard() == nil {
		if u.guideCoverWait.CompareAndSwap(false, true) {
			time.AfterFunc(4*time.Second, func() {
				fyne.Do(func() {
					if u.isClosed() {
						return
					}
					u.guideForceStart.Store(true)
					u.maybeStartGuide()
				})
			})
		}
		return
	}
	u.startGuide(false)
}

func (u *ui) startGuide(manual bool) {
	if u == nil || u.guide == nil {
		return
	}
	if u.loginOverlay != nil && u.loginOverlay.Visible() {
		return
	}
	if u.detail != nil && (u.detail.visible || (u.detail.surface != nil && u.detail.surface.Visible())) {
		return
	}
	// The tray's 使用引导 action bypasses in-window modals; starting underneath
	// a queue/account/cloud/USB dialog dims the card and runs timers on hidden
	// content. Match maybeStartGuide/Resume and refuse while an overlay is top.
	if u.win != nil && u.win.Canvas() != nil && u.win.Canvas().Overlays().Top() != nil {
		return
	}
	if manual {
		// showWindow already avoids Show for a visible window and raises it
		// with RequestFocus; gating on windowHidden left the tutorial running
		// invisibly when the tray item was used on an obscured window.
		u.showWindow()
	}
	u.guide.Start()
}

// guideLayer is a non-modal coach-mark overlay. It never mirrors or replaces
// the target widget; it pulses the target's own icon/surface and draws a
// guidance card above the normal UI. The rest of the window stays live, so the user can try the
// highlighted control while reading. Only the card itself consumes clicks.
type guideLayer struct {
	ui     *ui
	root   *fyne.Container
	steps  []guideStep
	active []int
	index  int
	target fyne.CanvasObject

	pulsers     []guidePulser
	extra       *fyne.Container
	cardHeight  float32
	card        *fyne.Container
	cardBg      *canvas.Rectangle
	cardBlocker *guideBlocker

	title    *widget.Label
	body     *widget.Label
	progress *widget.Label
	prev     *widget.Button
	next     *widget.Button
	skip     *widget.Button

	anim        *fyne.Animation
	animations  func() bool
	visible     bool
	paused      bool
	seenMarked  bool
	watchTicker *time.Ticker
	watchDone   chan struct{}

	lastTarget fyne.CanvasObject
	lastPos    fyne.Position
	lastSize   fyne.Size
	lastRoot   fyne.Size
	haveGeom   bool
}

func newGuideLayer(u *ui) *guideLayer {
	g := &guideLayer{ui: u, steps: u.guideSteps()}
	g.animations = func() bool { return u.app == nil || u.app.Settings().ShowAnimations() }

	g.title = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	g.title.SizeName = theme.SizeNameSubHeadingText
	g.body = widget.NewLabel("")
	g.body.Wrapping = fyne.TextWrapWord
	g.progress = widget.NewLabel("")
	g.progress.Alignment = fyne.TextAlignLeading
	g.progress.SizeName = theme.SizeNameCaptionText
	g.progress.Importance = widget.LowImportance
	g.prev = widget.NewButton("上一步", func() { g.move(-1) })
	g.prev.Importance = widget.LowImportance
	g.next = widget.NewButton("下一步", func() { g.move(1) })
	g.next.Importance = widget.HighImportance
	g.skip = widget.NewButton("跳过", func() { g.finish() })
	g.skip.Importance = widget.LowImportance
	buttons := container.NewHBox(g.skip, g.prev, g.next)
	g.extra = container.NewVBox()
	g.extra.Hide()
	// Legends report their last caption line late in the layout pass; this
	// fixed gap keeps the progress row clear of it.
	extraGap := cardSpacer(16)
	cardContent := container.NewVBox(g.title, g.body, g.extra, extraGap, g.progress, buttons)
	g.cardBg = canvas.NewRectangle(theme.Color(theme.ColorNameMenuBackground))
	g.cardBg.CornerRadius = 12
	g.cardBg.Shadow = canvas.Shadow{
		Color:      theme.Color(theme.ColorNameShadow),
		BlurRadius: 12,
		Offset:     fyne.NewPos(0, 4),
		Variant:    canvas.DropShadow,
	}
	g.cardBlocker = newGuideBlocker()
	// The card is 420 wide; the legend grid and its test both assume a 388
	// content area (420 - 2*16). container.NewPadded only insets 4px, which
	// pressed the title and buttons against the 12px rounded corners.
	g.card = container.NewStack(g.cardBlocker, g.cardBg,
		container.New(layout.NewCustomPaddedLayout(16, 16, 16, 16), cardContent))

	g.root = container.New(&guideLayout{layer: g}, g.card)
	g.root.Hide()
	return g
}

// planSteps locks the steps that have a visible target at start time, so
// progress totals and prev/next boundaries stay stable when a later step is
// skipped.
func (g *guideLayer) planSteps() []int {
	plan := make([]int, 0, len(g.steps))
	for i, step := range g.steps {
		if step.target == nil {
			continue
		}
		if target := step.target(g.ui); target != nil && target.Visible() {
			plan = append(plan, i)
		}
	}
	return plan
}

// applyTheme repaints the parts of the coach-mark that hold theme colours in
// canvas objects instead of asking the theme at paint time. The legend is
// rebuilt through showStep so its simulated controls use the new palette.
func (g *guideLayer) applyTheme() {
	if g == nil || g.cardBg == nil {
		return
	}
	g.cardBg.FillColor = theme.Color(theme.ColorNameMenuBackground)
	g.cardBg.Shadow.Color = theme.Color(theme.ColorNameShadow)
	g.cardBg.Refresh()
	if g.visible {
		// showStep starts with stopPulse, which writes each pulser's captured
		// (pre-theme) color back over the just-rethemed target. Drop the old
		// pulsers without restoring so the new palette survives the refresh.
		if g.anim != nil {
			g.anim.Stop()
			g.anim = nil
		}
		g.pulsers = nil
		g.showStep()
	}
	g.title.Refresh()
	g.body.Refresh()
	g.progress.Refresh()
	g.prev.Refresh()
	g.next.Refresh()
	g.skip.Refresh()
	g.root.Refresh()
}

func (g *guideLayer) Start() {
	if g == nil || g.ui == nil || g.ui.win == nil {
		return
	}
	if g.visible {
		return
	}
	if tip := g.ui.tooltipManager(); tip != nil {
		tip.Hide()
	}
	g.active = g.planSteps()
	if len(g.active) == 0 {
		return
	}
	g.paused = false
	g.index = 0
	g.ui.guideForceStart.Store(false)
	g.visible = true
	g.seenMarked = false
	g.haveGeom = false
	g.lastTarget = nil
	g.root.Show()
	g.root.Refresh()
	g.showStep()
	if g.visible {
		g.startWatch()
	}
}

// Pause hides the tour for a modal surface (login QR, detail sheet) while
// keeping the current step and seen state. Resume continues where it left off.
func (g *guideLayer) Pause() {
	if g == nil || !g.visible {
		return
	}
	g.paused = true
	g.visible = false
	g.stopPulse()
	g.stopWatch()
	g.root.Hide()
}

// Resume re-shows a paused tour, but never over the login overlay or detail
// sheet that caused the pause.
func (g *guideLayer) Resume() {
	if g == nil || !g.paused {
		return
	}
	if g.ui == nil || g.ui.isClosed() {
		return
	}
	if g.ui.loginOverlay != nil && g.ui.loginOverlay.Visible() {
		return
	}
	if g.ui.detail != nil && (g.ui.detail.visible || (g.ui.detail.surface != nil && g.ui.detail.surface.Visible())) {
		return
	}
	if g.ui.win != nil && g.ui.win.Canvas() != nil && g.ui.win.Canvas().Overlays().Top() != nil {
		return
	}
	g.paused = false
	g.visible = true
	g.haveGeom = false
	g.lastTarget = nil
	g.root.Show()
	g.root.Refresh()
	g.showStep()
	if g.visible {
		g.startWatch()
	}
}

func (g *guideLayer) move(delta int) {
	if g == nil || !g.visible {
		return
	}
	g.index += delta
	if g.index < 0 {
		g.index = 0
	}
	if g.index >= len(g.active) {
		g.finish()
		return
	}
	g.showStep()
}

func (g *guideLayer) showStep() {
	if g == nil || g.ui == nil {
		return
	}
	g.stopPulse()
	for g.index < len(g.active) {
		if g.active[g.index] < 0 || g.active[g.index] >= len(g.steps) {
			g.index++
			continue
		}
		step := g.steps[g.active[g.index]]
		target := fyne.CanvasObject(nil)
		if step.target != nil {
			target = step.target(g.ui)
		}
		if target != nil && target.Visible() {
			g.target = target
			g.title.SetText(step.title)
			g.body.SetText(step.body)
			g.cardHeight = step.cardHeight
			if step.legend != nil {
				g.extra.Objects = []fyne.CanvasObject{step.legend(g.ui)}
				g.extra.Show()
			} else {
				g.extra.Objects = nil
				g.extra.Hide()
			}
			g.extra.Refresh()
			g.progress.SetText(fmt.Sprintf("第 %d 步，共 %d 步", g.index+1, len(g.active)))
			g.prev.Enable()
			if g.index == 0 {
				g.prev.Disable()
			}
			if g.index == len(g.active)-1 {
				g.next.SetText("完成")
			} else {
				g.next.SetText("下一步")
			}
			g.seenMarked = true
			g.root.Refresh()
			g.startPulse()
			return
		}
		g.index++
	}
	g.finish()
}

// refreshTarget re-resolves the current step after a titlebar swap, catalog
// refresh or scroll. It only repaints when the target object actually changed.
func (g *guideLayer) refreshTarget() {
	if g == nil || g.ui == nil || !g.visible || g.index < 0 || g.index >= len(g.active) {
		return
	}
	step := g.steps[g.active[g.index]]
	if step.target == nil {
		return
	}
	target := step.target(g.ui)
	if target == nil || !target.Visible() {
		return
	}
	changed := false
	restartPulse := false
	if target != g.target {
		g.target = target
		changed = true
		restartPulse = true
	}
	pos, ok := g.ui.objectPosition(target)
	if !ok {
		if changed {
			g.root.Refresh()
		}
		return
	}
	size := target.Size()
	if size.Width <= 0 || size.Height <= 0 {
		size = target.MinSize()
	}
	rootSize := g.root.Size()
	if !g.haveGeom || target != g.lastTarget || pos != g.lastPos || size != g.lastSize || rootSize != g.lastRoot {
		g.lastTarget = target
		g.lastPos = pos
		g.lastSize = size
		g.lastRoot = rootSize
		g.haveGeom = true
		changed = true
	}
	if changed {
		g.root.Refresh()
	}
	if restartPulse {
		g.startPulse()
	}
}

func (g *guideLayer) startWatch() {
	g.stopWatch()
	ticker := time.NewTicker(guideWatchPeriod)
	done := make(chan struct{})
	g.watchTicker = ticker
	g.watchDone = done
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if g.ui == nil || g.ui.isClosed() {
					ticker.Stop()
					return
				}
				fyne.Do(func() {
					if g == nil || !g.visible {
						return
					}
					g.refreshTarget()
				})
			}
		}
	}()
}

func (g *guideLayer) stopWatch() {
	if g.watchTicker != nil {
		g.watchTicker.Stop()
		g.watchTicker = nil
	}
	if g.watchDone != nil {
		close(g.watchDone)
		g.watchDone = nil
	}
}

func (g *guideLayer) Stop() {
	if g == nil {
		return
	}
	g.visible = false
	g.paused = false
	g.target = nil
	g.stopPulse()
	g.stopWatch()
	if g.root != nil {
		g.root.Hide()
	}
}

func (g *guideLayer) finish() {
	if g == nil || !g.visible {
		return
	}
	marked := g.seenMarked
	g.Stop()
	if marked {
		g.ui.noteGuideSeen()
	}
}

// guidePulser is implemented by adapters that breathe one concrete visual
// element. The guide never draws a frame around the target.
type guidePulser interface {
	guidePulse(v float32)
	guidePulseStop()
}

func guideAlpha(c color.Color, factor float32) color.NRGBA {
	n := nrgba(c)
	n.A = uint8(float32(n.A) * factor)
	return n
}

// guideChipPulse scales and dims the chip's own icon around its center. The
// surrounding disc and corner state badge stay fixed so the titlebar does not
// flash a large colored block.
type guideChipPulse struct {
	chip     *chip
	base     float64
	baseSize fyne.Size
	basePos  fyne.Position
	captured bool
}

func (p *guideChipPulse) guidePulse(v float32) {
	if p == nil || p.chip == nil || p.chip.icon == nil {
		return
	}
	icon := p.chip.icon
	if !p.captured {
		p.base = icon.Translucency
		// MinSize survives an unlaid-out test UI and the chip renderer always
		// sizes the glyph back to it, so it is the stable restore target.
		p.baseSize = icon.MinSize()
		p.basePos = icon.Position()
		p.captured = true
	}
	scale := 1 + 0.14*v
	size := fyne.NewSize(p.baseSize.Width*scale, p.baseSize.Height*scale)
	center := fyne.NewPos(p.basePos.X+p.baseSize.Width/2, p.basePos.Y+p.baseSize.Height/2)
	icon.Resize(size)
	icon.Move(fyne.NewPos(center.X-size.Width/2, center.Y-size.Height/2))
	icon.Translucency = p.base + float64(0.7*v)
	icon.Refresh()
}

func (p *guideChipPulse) guidePulseStop() {
	if p == nil || p.chip == nil || p.chip.icon == nil {
		return
	}
	// Undo the geometric pulse. applyChipVisual only restores colors, so
	// without this a guide paused mid-breath left the 32px disc holding a
	// permanently enlarged (and possibly offset) service glyph.
	if p.captured {
		p.chip.icon.Resize(p.baseSize)
		p.chip.icon.Move(p.basePos)
	}
	// Re-apply the chip's current state instead of the snapshot captured when
	// the pulse began: the tour is non-modal and the user may have connected
	// the Kindle or changed accounts while it was running.
	p.chip.applyChipVisual()
	p.chip.content.Refresh()
	p.chip.icon.Refresh()
}

// guideBadgePulse scales and fades a cover action badge (download/cancel)
// around its own center.
type guideBadgePulse struct {
	badge     *coverActionBadge
	circleSz  fyne.Size
	circlePos fyne.Position
	glyphSz   fyne.Size
	glyphPos  fyne.Position
	captured  bool
}

func (p *guideBadgePulse) guidePulse(v float32) {
	if p == nil || p.badge == nil {
		return
	}
	b := p.badge
	if !p.captured {
		p.circleSz = b.circle.Size()
		p.circlePos = b.circle.Position()
		p.glyphSz = b.glyph.Size()
		p.glyphPos = b.glyph.Position()
		p.captured = true
	}
	scale := 1 + 0.16*v
	cx := p.circlePos.X + p.circleSz.Width/2
	cy := p.circlePos.Y + p.circleSz.Height/2
	circleSize := fyne.NewSize(p.circleSz.Width*scale, p.circleSz.Height*scale)
	b.circle.Resize(circleSize)
	b.circle.Move(fyne.NewPos(cx-circleSize.Width/2, cy-circleSize.Height/2))
	gx := p.glyphPos.X + p.glyphSz.Width/2
	gy := p.glyphPos.Y + p.glyphSz.Height/2
	glyphSize := fyne.NewSize(p.glyphSz.Width*scale, p.glyphSz.Height*scale)
	b.glyph.Resize(glyphSize)
	b.glyph.Move(fyne.NewPos(gx-glyphSize.Width/2, gy-glyphSize.Height/2))
	b.glyph.Color = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: uint8(255 * (1 - 0.8*v))}
	b.circle.Refresh()
	b.glyph.Refresh()
}

func (p *guideBadgePulse) guidePulseStop() {
	if p == nil || p.badge == nil || !p.captured {
		return
	}
	b := p.badge
	// Do not restore the captured fill: applyCoverState may have changed the
	// badge while the user interacted. Only undo the geometric pulse.
	if p.captured {
		b.circle.Resize(p.circleSz)
		b.circle.Move(p.circlePos)
		b.glyph.Resize(p.glyphSz)
		b.glyph.Move(p.glyphPos)
	}
	b.glyph.Color = color.White
	b.circle.Refresh()
	b.glyph.Refresh()
}

// guideActionPulse scales a custom action button's icon and flashes its own
// background. Unlike widget.Button, actionButton exposes the icon so the
// animation can grow it without touching the toolbar layout.
type guideActionPulse struct {
	btn      *actionButton
	baseSize fyne.Size
	basePos  fyne.Position
	captured bool
}

func (p *guideActionPulse) guidePulse(v float32) {
	if p == nil || p.btn == nil || p.btn.icon == nil {
		return
	}
	b := p.btn
	if !p.captured {
		p.baseSize = b.icon.Size()
		p.basePos = b.icon.Position()
		p.captured = true
	}
	scale := 1 + 0.2*v
	center := fyne.NewPos(p.basePos.X+p.baseSize.Width/2, p.basePos.Y+p.baseSize.Height/2)
	size := fyne.NewSize(p.baseSize.Width*scale, p.baseSize.Height*scale)
	b.icon.Resize(size)
	b.icon.Move(fyne.NewPos(center.X-size.Width/2, center.Y-size.Height/2))
	if v > 0.5 {
		// Flash the hover surface, not the primary fill: only applyTheme
		// recolors the label and icon, so a primary flash left the dark
		// foreground glyph on blue at ~2.8:1 (light) / 2.0:1 (dark).
		b.background.FillColor = theme.Color(theme.ColorNameHover)
	} else {
		b.applyTheme()
	}
	b.icon.Refresh()
	b.background.Refresh()
}

func (p *guideActionPulse) guidePulseStop() {
	if p == nil || p.btn == nil || p.btn.icon == nil || !p.captured {
		return
	}
	b := p.btn
	if p.captured {
		b.icon.Resize(p.baseSize)
		b.icon.Move(p.basePos)
	}
	// Let the button's current disabled/importance/hover state choose the
	// surface colour; a snapshot from pulse start may be stale.
	b.applyTheme()
	b.icon.Refresh()
}

// guideTextPulse breathes a canvas text color; used for one-line book titles.
type guideTextPulse struct {
	text *canvas.Text
	base color.Color
}

func (p *guideTextPulse) guidePulse(v float32) {
	p.text.Color = guideAlpha(p.base, 1-0.8*v)
	p.text.Refresh()
}

func (p *guideTextPulse) guidePulseStop() {
	p.text.Color = p.base
	p.text.Refresh()
}

// guideImagePulse fades an image without scaling it; used for covers.
type guideImagePulse struct {
	img  *canvas.Image
	base float64
}

func (p *guideImagePulse) guidePulse(v float32) {
	p.img.Translucency = p.base + (1-p.base)*float64(0.7*v)
	p.img.Refresh()
}

func (p *guideImagePulse) guidePulseStop() {
	p.img.Translucency = p.base
	p.img.Refresh()
}

// guideCountPulse dims one hot/friend/own number and its mismatch dot.
type guideCountPulse struct {
	badge     *countBadge
	text, dot color.Color
}

func (p *guideCountPulse) guidePulse(v float32) {
	p.badge.text.Color = guideAlpha(p.text, 1-0.8*v)
	p.badge.dot.FillColor = guideAlpha(p.dot, 1-0.8*v)
	p.badge.text.Refresh()
	p.badge.dot.Refresh()
}

func (p *guideCountPulse) guidePulseStop() {
	p.badge.text.Color = p.text
	p.badge.dot.FillColor = p.dot
	p.badge.text.Refresh()
	p.badge.dot.Refresh()
}

// guideProgressPulse dims both the filled and unread parts of the progress bar.
type guideProgressPulse struct {
	progress    *dualProgress
	track, fill color.Color
}

func (p *guideProgressPulse) guidePulse(v float32) {
	p.progress.track.FillColor = guideAlpha(p.track, 1-0.8*v)
	p.progress.fill.FillColor = guideAlpha(p.fill, 1-0.8*v)
	p.progress.track.Refresh()
	p.progress.fill.Refresh()
}

func (p *guideProgressPulse) guidePulseStop() {
	p.progress.track.FillColor = p.track
	p.progress.fill.FillColor = p.fill
	p.progress.track.Refresh()
	p.progress.fill.Refresh()
}

func (g *guideLayer) collectPulsers() []guidePulser {
	if g == nil || g.target == nil {
		return nil
	}
	switch t := g.target.(type) {
	case *chip:
		return []guidePulser{&guideChipPulse{chip: t}}
	case *coverActionBadge:
		return []guidePulser{&guideBadgePulse{badge: t}}
	case *actionButton:
		return []guidePulser{&guideActionPulse{btn: t}}
	case *canvas.Text:
		return []guidePulser{&guideTextPulse{text: t, base: t.Color}}
	case *canvas.Image:
		return []guidePulser{&guideImagePulse{img: t, base: t.Translucency}}
	case *dualProgress:
		return []guidePulser{&guideProgressPulse{progress: t, track: t.track.FillColor, fill: t.fill.FillColor}}
	case *countBadge:
		return []guidePulser{&guideCountPulse{badge: t, text: t.text.Color, dot: t.dot.FillColor}}
	case *fyne.Container:
		var out []guidePulser
		for _, child := range t.Objects {
			switch child := child.(type) {
			case *countBadge:
				out = append(out, &guideCountPulse{badge: child, text: child.text.Color, dot: child.dot.FillColor})
			case *actionButton:
				out = append(out, &guideActionPulse{btn: child})
			}
		}
		return out
	}
	return nil
}

func (g *guideLayer) startPulse() {
	g.stopPulse()
	g.pulsers = g.collectPulsers()
	if len(g.pulsers) == 0 {
		return
	}
	if g.animations != nil && !g.animations() {
		// Reduced motion: hold a readable dim state, no animation.
		for _, p := range g.pulsers {
			p.guidePulse(0.6)
		}
		return
	}
	g.anim = fyne.NewAnimation(guidePulsePeriod, func(v float32) {
		for _, p := range g.pulsers {
			p.guidePulse(v)
		}
	})
	g.anim.AutoReverse = true
	// Three breaths keep attention without a perpetual motion loop
	// (WCAG 2.2.2).
	g.anim.RepeatCount = 3
	g.anim.Curve = fyne.AnimationEaseInOut
	g.anim.Start()
}

func (g *guideLayer) stopPulse() {
	if g.anim != nil {
		g.anim.Stop()
		g.anim = nil
	}
	for _, p := range g.pulsers {
		p.guidePulseStop()
	}
	g.pulsers = nil
}

// guideBlocker swallows clicks on the guidance card body so taps do not fall
// through to the shelf. It is sized to the card, never to the window.
type guideBlocker struct {
	widget.BaseWidget
}

func newGuideBlocker() *guideBlocker {
	b := &guideBlocker{}
	b.ExtendBaseWidget(b)
	return b
}

func (b *guideBlocker) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (b *guideBlocker) Tapped(*fyne.PointEvent)        {}
func (b *guideBlocker) Scrolled(*fyne.ScrollEvent)     {}
func (b *guideBlocker) MouseIn(*desktop.MouseEvent)    {}
func (b *guideBlocker) MouseMoved(*desktop.MouseEvent) {}
func (b *guideBlocker) MouseOut()                      {}
func (b *guideBlocker) Cursor() desktop.Cursor         { return desktop.DefaultCursor }

// guideLayout positions the highlight ring and card from the live target
// position. It runs on every overlay resize and watch tick, so window resizes
// and titlebar changes keep the callout attached.
type guideLayout struct {
	layer *guideLayer
}

func (l *guideLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	g := l.layer
	if g == nil || !g.visible || len(objects) < 1 {
		return
	}
	x, y := size.Width/2-80, size.Height/2-30
	w, h := float32(160), float32(60)
	if g.target != nil {
		if pos, ok := g.ui.objectPosition(g.target); ok {
			x, y = pos.X, pos.Y
			ts := g.target.Size()
			if ts.Width <= 0 || ts.Height <= 0 {
				ts = g.target.MinSize()
			}
			w, h = ts.Width, ts.Height
		}
	}
	// Offscreen targets (virtualized cards) fall back to a centered card.
	if x+w < 0 || y+h < 0 || x > size.Width || y > size.Height {
		x, y = size.Width/2-80, size.Height/2-30
		w, h = 160, 60
	}

	cardW := guideCardWidth
	if cardW > size.Width-24 {
		cardW = size.Width - 24
	}
	if cardW < 120 {
		cardW = 120
	}
	// Resize before measuring: the wrapped body label and the optional
	// legend only report their true height once the card has its final
	// width. Re-measure a couple of times so a freshly built legend cannot
	// overlap the progress row on the first layout pass.
	// Each step declares a generous minimum card height. Fyne's wrapped-label
	// MinSize can lag one layout pass after a legend is swapped in, so we take
	// the larger of that declaration and the live measurement instead of
	// letting the first pass clip the buttons.
	cardH := g.cardHeight
	if cardH <= 0 {
		cardH = 210
	}
	// Measure at the final width. The body label wraps according to the
	// card's current width, so measuring a 120px-wide first frame made the
	// card reserve far more height than its 420px layout needs.
	for pass := 0; pass < 2; pass++ {
		g.card.Resize(fyne.NewSize(cardW, cardH))
		measured := g.card.MinSize().Height
		if measured <= cardH {
			break
		}
		cardH = measured
	}
	cardH += 8
	g.card.Resize(fyne.NewSize(cardW, cardH))

	cardX := x
	if cardX+cardW > size.Width-12 {
		cardX = size.Width - cardW - 12
	}
	if cardX < 12 {
		cardX = 12
	}
	cardY := y + h + 14
	if cardY+cardH > size.Height-12 {
		cardY = y - cardH - 14
	}
	if cardY < 12 {
		cardY = 12
	}
	// A tall callout (the 400px badge step) can fit neither below nor above a
	// mid-screen target; clamping then parks it on top of the very element it
	// explains. Fall back to the target's right/left side, which keeps the
	// anchor visible.
	overlaps := func(cx, cy float32) bool {
		return cx < x+w && cx+cardW > x && cy < y+h && cy+cardH > y
	}
	if g.target != nil && overlaps(cardX, cardY) {
		maxY := size.Height - cardH - 12
		if maxY < 12 {
			maxY = 12
		}
		sideY := y
		if sideY > maxY {
			sideY = maxY
		}
		if sideY < 12 {
			sideY = 12
		}
		if rx := x + w + 14; rx+cardW <= size.Width-12 {
			cardX, cardY = rx, sideY
		} else if lx := x - cardW - 14; lx >= 12 {
			cardX, cardY = lx, sideY
		}
	}
	g.card.Move(fyne.NewPos(cardX, cardY))
}

func (l *guideLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(1, 1)
}

func guideCaption(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.SizeName = theme.SizeNameCaptionText
	l.Alignment = fyne.TextAlignCenter
	l.Wrapping = fyne.TextWrapOff
	l.Truncation = fyne.TextTruncateEllipsis
	return l
}

func guideLegendSlot(obj fyne.CanvasObject, height float32) fyne.CanvasObject {
	spacer := canvas.NewRectangle(color.Transparent)
	spacer.SetMinSize(fyne.NewSize(1, height))
	return container.NewStack(spacer, obj)
}

func guideLegendPedestal(icon fyne.CanvasObject) fyne.CanvasObject {
	// 24px icons, 28px badges and 40px chips must sit on one optical line.
	return guideLegendSlot(container.NewCenter(icon), guideLegendIconHeight)
}

func guideLegendCell(icon fyne.CanvasObject, caption string) fyne.CanvasObject {
	return container.NewVBox(
		guideLegendPedestal(icon),
		guideLegendSlot(guideCaption(caption), guideLegendTextHeight),
	)
}

func guideLegendTallCell(icon fyne.CanvasObject, title, hint string) fyne.CanvasObject {
	titleLabel := widget.NewLabelWithStyle(title, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	titleLabel.SizeName = theme.SizeNameCaptionText
	titleLabel.Truncation = fyne.TextTruncateEllipsis
	return container.NewVBox(
		guideLegendPedestal(icon),
		guideLegendSlot(titleLabel, guideLegendTextHeight),
		guideLegendSlot(guideCaption(hint), guideLegendTextHeight),
	)
}

func guideLegendGroup(title string) fyne.CanvasObject {
	l := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	l.SizeName = theme.SizeNameText
	l.Truncation = fyne.TextTruncateEllipsis
	return l
}

// guideLegendRowLayout centers a row of fixed-width cells. Unlike
// GridWithColumns it never stretches cells to fill the card, so a 2-item,
// 3-item or 4-item group keeps its own optical rhythm.
type guideLegendRowLayout struct {
	cellWidth float32
	gap       float32
	height    float32
}

func (l *guideLegendRowLayout) rowHeight(objects []fyne.CanvasObject) float32 {
	height := l.height
	for _, obj := range objects {
		if measured := obj.MinSize().Height; measured > height {
			height = measured
		}
	}
	return height
}

func (l *guideLegendRowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	n := len(objects)
	if n == 0 {
		return
	}
	width := l.cellWidth
	if maxWidth := (size.Width - l.gap*float32(n-1)) / float32(n); width > maxWidth {
		width = maxWidth
	}
	if width < 24 {
		width = 24
	}
	total := width*float32(n) + l.gap*float32(n-1)
	x := (size.Width - total) / 2
	if x < 0 {
		x = 0
	}
	height := l.rowHeight(objects)
	for _, obj := range objects {
		obj.Resize(fyne.NewSize(width, height))
		obj.Move(fyne.NewPos(x, 0))
		x += width + l.gap
	}
}

func (l *guideLegendRowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	n := len(objects)
	if n == 0 {
		return fyne.NewSize(1, l.height)
	}
	return fyne.NewSize(float32(n)*48+l.gap*float32(n-1), l.rowHeight(objects))
}

func guideLegendRow(height float32, cells ...fyne.CanvasObject) fyne.CanvasObject {
	return container.New(
		&guideLegendRowLayout{cellWidth: guideLegendCellWidth, gap: guideLegendCellGap, height: height},
		cells...,
	)
}

func guideLegendSection(title string, rows ...fyne.CanvasObject) fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, 0, len(rows)+1)
	objects = append(objects, guideLegendGroup(title))
	objects = append(objects, rows...)
	return container.NewVBox(objects...)
}

func guideStateChip(kind string, dark bool, state chipState) fyne.CanvasObject {
	tone := statusTone(state, dark)
	c := newChip(kind, "", tone, nil)
	c.SetStatus("", tone, state)
	// Only the busy tile blinks; stopping it also resets the icon opacity,
	// which would undo the dimmed off-state visual this legend explains.
	if state == chipBusy {
		c.stopBlink()
	}
	return container.NewGridWrap(fyne.NewSize(chipHit, chipHit), c)
}

func guideKindleLegend(u *ui) fyne.CanvasObject {
	dark := u != nil && u.dark
	usb := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(guideStateChip("kindledevice", dark, chipOff), "– 未连接"),
		guideLegendCell(guideStateChip("kindledevice", dark, chipOn), "✓ 已连接"),
		guideLegendCell(guideStateChip("kindledevice", dark, chipBusy), "… 连接中"),
		guideLegendCell(guideStateChip("kindledevice", dark, chipError), "! 失败"),
	)
	cloud := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(guideStateChip("kindlecloud", dark, chipOff), "– 未授权"),
		guideLegendCell(guideStateChip("kindlecloud", dark, chipBusy), "… 未选设备"),
		guideLegendCell(guideStateChip("kindlecloud", dark, chipOn), "✓ 已就绪"),
	)
	return container.NewVBox(
		guideLegendSection("USB 阅读器", usb),
		cardSpacer(6),
		guideLegendSection("Kindle 云端", cloud),
	)
}

func guideCountsLegend(u *ui) fyne.CanvasObject {
	dark := u != nil && u.dark
	hot := newCountBadge("hot", hotAccent(dark), "热 10", nil)
	hot.SetDot(hex("#ef4444"), true)
	friend := newCountBadge("friend", publicAccent(dark), "友 88", nil)
	mine := newCountBadge("own", ownAccent(dark), "我 0", nil)
	row := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(hot, "热门划线"),
		guideLegendCell(friend, "书友想法"),
		guideLegendCell(mine, "我的笔记"),
	)
	return container.NewVBox(row, guideCaption("红点：云端与本地计数不一致"))
}

func guideProgressLegend(u *ui) fyne.CanvasObject {
	p := newDualProgress(nil)
	p.Set(64, true)
	bar := container.NewGridWrap(fyne.NewSize(240, progressBarHeight), p)
	return container.NewVBox(container.NewCenter(bar), guideCaption("蓝色=已读  灰色=未读；0 时隐藏"))
}

func guideEmptyBadge() fyne.CanvasObject {
	c := canvas.NewCircle(color.Transparent)
	// A 1px Disabled ring fell below 3:1 in the light theme. Slate keeps the
	// "no badge" affordance visible in both themes without looking active.
	c.StrokeColor = hex("#64748b")
	c.StrokeWidth = 1.5
	return c
}

func guideLegendIconCell(icon fyne.Resource, title, hint string) fyne.CanvasObject {
	img := canvas.NewImageFromResource(icon)
	img.FillMode = canvas.ImageFillContain
	wrapped := container.NewGridWrap(fyne.NewSize(24, 24), img)
	return guideLegendTallCell(wrapped, title, hint)
}

func guideStatusLegend() fyne.CanvasObject {
	return guideLegendRow(guideLegendTallHeight,
		guideLegendIconCell(theme.ListIcon(), "下载队列", "查看/取消任务"),
		guideLegendIconCell(theme.UploadIcon(), "同步进度", "写回阅读进度"),
		guideLegendIconCell(theme.NavigateNextIcon(), "查看详情", "打开书目详情"),
	)
}

func guideTrayLegend() fyne.CanvasObject {
	return guideLegendRow(guideLegendTallHeight,
		guideLegendIconCell(theme.VisibilityIcon(), "显示窗口", "恢复前台"),
		guideLegendIconCell(theme.HelpIcon(), "使用引导", "重看教程"),
		guideLegendIconCell(theme.SettingsIcon(), "应用设置", "主题/自启动"),
		guideLegendIconCell(theme.LogoutIcon(), "退出应用", "结束后台任务"),
	)
}

func guideBadgeLegend(u *ui) fyne.CanvasObject {
	down := newCoverActionBadge("↓", hex("#0f766e"), nil)
	busy := newCoverActionBadge("×", hex("#b91c1c"), nil)
	badgeRow := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), down), "↓ 未下载"),
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), busy), "× 下载中/取消"),
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), guideEmptyBadge()), "无角标 已下载"),
	)
	blueDot := newDotButton(hex("#2563eb"), nil)
	amberDot := newDotButton(hex("#2563eb"), nil)
	amberDot.setSyncState(true, false)
	redDot := newDotButton(hex("#2563eb"), nil)
	redDot.setSyncState(false, true)
	dotRow := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), blueDot), "蓝点 有更新"),
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), amberDot), "橙点 同步中"),
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), redDot), "红点 部分失败"),
	)
	cloud := newCoverTransportBadge()
	cloud.SetKind("cloud")
	usb := newCoverTransportBadge()
	usb.SetKind("usb")
	sourceRow := guideLegendRow(guideLegendRowHeight,
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), cloud), "云朵 云端投送"),
		guideLegendCell(container.NewGridWrap(fyne.NewSize(coverBadgeSize, coverBadgeSize), usb), "USB 本地传输"),
	)
	return container.NewVBox(
		guideLegendSection("右上角 · 下载与同步", badgeRow, dotRow),
		cardSpacer(6),
		guideLegendSection("右下角 · 投送方式", sourceRow),
	)
}

// objectPosition returns target's position in overlay coordinates. The driver
// walk reaches widget renderers (download badge) and accounts for scrolling;
// the container walk is a fallback for test canvases without a driver.
func (u *ui) objectPosition(target fyne.CanvasObject) (fyne.Position, bool) {
	if u == nil || target == nil {
		return fyne.Position{}, false
	}
	if u.app != nil && u.app.Driver() != nil {
		if pos := u.app.Driver().AbsolutePositionForObject(target); pos.X != 0 || pos.Y != 0 {
			// The driver reports canvas coordinates; the guide layer lives at
			// the content root's origin, which Fyne pads by theme.Padding().
			if u.root != nil {
				pos = pos.Subtract(u.root.Position())
			}
			return pos, true
		}
	}
	return absolutePosition(u.root, target)
}

// absolutePosition walks the known container tree and returns target's
// position in overlay coordinates. It intentionally only understands
// *fyne.Container and exists as a driver-less fallback.
func absolutePosition(root, target fyne.CanvasObject) (fyne.Position, bool) {
	return walkPosition(root, target, fyne.NewPos(0, 0))
}

func walkPosition(obj, target fyne.CanvasObject, offset fyne.Position) (fyne.Position, bool) {
	if obj == nil {
		return fyne.Position{}, false
	}
	if obj == target {
		return offset, true
	}
	c, ok := obj.(*fyne.Container)
	if !ok {
		return fyne.Position{}, false
	}
	for _, child := range c.Objects {
		pos := fyne.NewPos(offset.X+child.Position().X, offset.Y+child.Position().Y)
		if p, ok := walkPosition(child, target, pos); ok {
			return p, true
		}
	}
	return fyne.Position{}, false
}

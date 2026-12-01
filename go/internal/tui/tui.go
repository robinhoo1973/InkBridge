package tui

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
	termbox "github.com/nsf/termbox-go"

	"github.com/robinhoo1973/InkBridge/go/internal/kindle"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// Item is one catalog row.
type Item struct {
	ID         string
	Title      string
	Author     string
	Status     string
	Notes      int
	NewNotes   int
	OnShelf    bool
	OnKOReader bool
	Data       any
}

// Action receives the selected item.
type Action func(Item) error

// App is the InkBridge curses-style front end built on termbox.
type App struct {
	Title    string
	Account  string
	Device   string
	Items    []Item
	Refresh  func() ([]Item, error)
	Download Action
	Convert  Action
	Notes    Action
	Detail   func(Item) string

	// Login starts a QR login and returns the streaming process.
	Login func() (*omni.LoginSession, error)
	// NeedsLogin asks the UI to open the QR overlay on startup.
	NeedsLogin func() bool
	// OnLogin refreshes the session after a successful QR scan.
	OnLogin func() error
}

type result struct {
	err        error
	items      []Item
	refreshErr error
}

type loginResult struct {
	session *omni.LoginSession
	err     error
}

type screen struct {
	app *App

	items   []Item
	cursor  int
	offset  int
	message string

	detail       []string
	detailScroll int

	busy     bool
	spin     int
	results  chan result
	stopSpin chan struct{}
	spinning bool

	login        *omni.LoginSession
	loginWait    chan struct{}
	loginErr     string
	loginScroll  int
	loginLoading bool
	loginCh      chan loginResult
	stopLogin    chan struct{}

	confirm        *confirmState
	catalog        bool
	quit           bool
	refreshOnly    bool
	initialRefresh bool
	loginOnly      bool
	loginOK        bool
}

type confirmState struct {
	label  string
	action Action
}

// WaitKindle shows a connect-Kindle screen until a labelled partition appears.
// It returns false when the terminal cannot start or the user quits.
func WaitKindle() bool {
	if err := termbox.Init(); err != nil {
		return false
	}
	defer termbox.Close()
	termbox.SetInputMode(termbox.InputEsc)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	events := make(chan termbox.Event)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			ev := termbox.PollEvent()
			select {
			case <-stop:
				return
			case events <- ev:
			}
		}
	}()
	for {
		if _, ok := kindle.FindPartition(); ok {
			return true
		}
		w, h := termbox.Size()
		termbox.Clear(termbox.ColorDefault, termbox.ColorDefault)
		title := "Kindle × 微信读书 同步工具   v" + version.String()
		put(centerX(title, w), 1, fit(title, w-2), termbox.ColorDefault, termbox.ColorDefault, termbox.AttrBold)
		lines := []string{
			"未检测到 Kindle",
			"",
			"请用 USB 连接 Kindle，保持屏幕解锁并选择「连接电脑」。",
			"连接成功后自动继续。",
		}
		if runtime.GOOS == "windows" {
			lines = append(lines, "", "Windows 需要出现盘符且卷标包含 Kindle。", "仅显示为 MTP 便携设备时本工具无法写入。")
		}
		lines = append(lines, "", "Q 退出")
		start := max(3, h/2-len(lines)/2)
		for i, line := range lines {
			if start+i < h-4 {
				put(centerX(line, w), start+i, fit(line, w-4), termbox.ColorDefault, termbox.ColorDefault, 0)
			}
		}
		put(1, h-3, "等待 Kindle USB 连接", termbox.ColorDefault, termbox.ColorDefault, 0)
		right := "微信读书已登录  ·  USB未连接"
		if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1" {
			right = "微信读书未登录  ·  USB未连接"
		}
		put(max(1, w-1-runewidth.StringWidth(right)), h-3, fit(right, w-2), termbox.ColorDefault, termbox.ColorDefault, 0)
		frame(w, h)
		hsep(2, w)
		hsep(h-4, w)
		_ = termbox.Flush()
		select {
		case ev := <-events:
			if ev.Type == termbox.EventKey && (ev.Ch == 'q' || ev.Ch == 'Q' || ev.Key == termbox.KeyCtrlC) {
				return false
			}
		case <-ticker.C:
		}
	}
}

// Login shows only the QR login screen. It returns true after a successful
// scan and false when the user quits or the login fails.
func Login(app *App) bool {
	if err := termbox.Init(); err != nil {
		return false
	}
	defer termbox.Close()
	termbox.SetInputMode(termbox.InputEsc)
	s := &screen{
		app:       app,
		results:   make(chan result, 1),
		loginOnly: true,
	}
	s.startLogin()
	if err := s.loop(); err != nil {
		return false
	}
	return s.loginOK
}

// Run blocks until the user quits.
func Run(app *App) error {
	if err := termbox.Init(); err != nil {
		return err
	}
	defer termbox.Close()
	termbox.SetInputMode(termbox.InputEsc)
	s := &screen{
		app:     app,
		items:   app.Items,
		results: make(chan result, 1),
	}
	s.catalog = !(app.NeedsLogin != nil && app.NeedsLogin())
	if s.catalog {
		s.initialRefresh = true
		s.startRefresh("正在读取书架…")
	} else {
		s.startLogin()
	}
	return s.loop()
}

func (s *screen) loop() error {
	for {
		s.drain()
		if s.quit {
			return nil
		}
		s.draw()
		ev := termbox.PollEvent()
		switch ev.Type {
		case termbox.EventResize:
			continue
		case termbox.EventInterrupt:
			s.drain()
			continue
		case termbox.EventKey:
			if s.catalog {
				s.handleCatalog(ev)
			} else {
				s.handleLogin(ev)
			}
			if s.quit {
				return nil
			}
		}
	}
}

func (s *screen) handleCatalog(ev termbox.Event) {
	if ev.Key == termbox.KeyCtrlC {
		s.stop()
		s.quit = true
		return
	}
	if s.confirm != nil {
		switch ev.Ch {
		case 'y', 'Y':
			c := s.confirm
			s.confirm = nil
			s.runAction(c.action, "正在上传笔记…")
		case 'n', 'N', 'q', 'Q':
			s.confirm = nil
			s.message = "已取消"
		}
		return
	}
	if s.detail != nil {
		s.handleDetail(ev)
		return
	}
	switch ev.Key {
	case termbox.KeyCtrlC:
		s.stop()
		s.quit = true
		return
	case termbox.KeyArrowUp:
		if s.cursor > 0 {
			s.cursor--
		}
		return
	case termbox.KeyArrowDown:
		if s.cursor+1 < len(s.items) {
			s.cursor++
		}
		return
	case termbox.KeyPgup:
		s.cursor -= 10
		if s.cursor < 0 {
			s.cursor = 0
		}
		return
	case termbox.KeyPgdn:
		s.cursor += 10
		if s.cursor >= len(s.items) {
			s.cursor = max(0, len(s.items)-1)
		}
		return
	case termbox.KeyEnter:
		s.openDetail()
		return
	case termbox.KeyEsc:
		return
	}
	switch ev.Ch {
	case 'q', 'Q':
		s.stop()
		s.quit = true
	case 'r', 'R':
		s.startRefresh("刷新中…")
	case 'w', 'W':
		s.runAction(s.app.Download, "正在下载到 KoReader…")
	case 'k', 'K':
		s.runAction(s.app.Convert, "正在转换并推送到 Kindle…")
	case 's', 'S':
		if s.app.Notes == nil || len(s.items) == 0 || s.cursor >= len(s.items) {
			return
		}
		item := s.items[s.cursor]
		if item.NewNotes == 0 {
			s.message = "没有新笔记"
			return
		}
		s.confirm = &confirmState{
			label:  fmt.Sprintf("确认上传 %d 条笔记到微信读书？Y/N", item.NewNotes),
			action: s.app.Notes,
		}
	}
}

func (s *screen) handleDetail(ev termbox.Event) {
	h, _ := termbox.Size()
	visible := max(1, h-7)
	switch ev.Key {
	case termbox.KeyEsc, termbox.KeyEnter:
		s.detail = nil
		s.detailScroll = 0
		return
	case termbox.KeyArrowUp:
		s.detailScroll--
	case termbox.KeyArrowDown:
		s.detailScroll++
	case termbox.KeyPgup:
		s.detailScroll -= visible
	case termbox.KeyPgdn:
		s.detailScroll += visible
	}
	if s.detailScroll < 0 {
		s.detailScroll = 0
	}
	if s.detailScroll > max(0, len(s.detail)-visible) {
		s.detailScroll = max(0, len(s.detail)-visible)
	}
}

func (s *screen) handleLogin(ev termbox.Event) {
	if ev.Key == termbox.KeyCtrlC {
		s.stop()
		s.quit = true
		return
	}
	if s.loginErr != "" {
		if ev.Key == termbox.KeyArrowUp || ev.Key == termbox.KeyPgup {
			s.loginScroll--
			if s.loginScroll < 0 {
				s.loginScroll = 0
			}
			return
		}
		if ev.Key == termbox.KeyArrowDown || ev.Key == termbox.KeyPgdn {
			s.loginScroll++
			return
		}
	}
	switch ev.Ch {
	case 'q', 'Q':
		if s.login != nil {
			s.login.Stop()
		}
		s.stopLoginWait()
		s.quit = true
	case 'r', 'R':
		if s.login == nil && s.loginErr != "" {
			s.loginErr = ""
			s.loginScroll = 0
			s.startLogin()
		}
	}
}

func (s *screen) stop() {
	if s.stopSpin != nil {
		close(s.stopSpin)
		s.stopSpin = nil
		s.spinning = false
	}
	if s.stopLogin != nil {
		close(s.stopLogin)
		s.stopLogin = nil
	}
	if s.login != nil {
		s.login.Stop()
	}
}

func (s *screen) drain() {
	if s.loginLoading {
		select {
		case r := <-s.loginCh:
			s.loginLoading = false
			s.stopLoginWait()
			if r.err != nil {
				s.loginErr = r.err.Error()
				return
			}
			s.login = r.session
			s.startLoginTicker()
		default:
		}
	}
	if s.login != nil {
		select {
		case <-s.login.Done():
			s.finishLogin()
		default:
		}
	}
	if s.busy {
		select {
		case r := <-s.results:
			s.busy = false
			if s.stopSpin != nil {
				close(s.stopSpin)
				s.stopSpin = nil
				s.spinning = false
			}
			if r.err != nil {
				s.message = "失败: " + r.err.Error()
			} else if r.refreshErr != nil {
				s.message = "刷新失败: " + r.refreshErr.Error()
			} else if s.initialRefresh {
				s.message = ""
				s.initialRefresh = false
			} else if s.refreshOnly {
				s.message = "已刷新"
			} else {
				s.message = "完成"
			}
			s.refreshOnly = false
			if r.items != nil {
				s.applyItems(r.items)
			}
		default:
		}
	}
}

func (s *screen) startRefresh(verb string) {
	if s.busy || s.app.Refresh == nil {
		return
	}
	s.busy = true
	s.refreshOnly = true
	s.message = verb
	go func() {
		items, err := s.app.Refresh()
		s.results <- result{items: items, refreshErr: err}
		termbox.Interrupt()
	}()
	s.startSpinner()
}

func (s *screen) runAction(action Action, verb string) {
	if action == nil || s.busy || len(s.items) == 0 || s.cursor >= len(s.items) {
		return
	}
	item := s.items[s.cursor]
	s.busy = true
	s.refreshOnly = false
	s.initialRefresh = false
	s.message = verb
	go func() {
		err := action(item)
		r := result{err: err}
		if err == nil && s.app.Refresh != nil {
			r.items, r.refreshErr = s.app.Refresh()
		}
		s.results <- r
		termbox.Interrupt()
	}()
	s.startSpinner()
}

func (s *screen) startSpinner() {
	if s.spinning {
		return
	}
	s.spinning = true
	stop := make(chan struct{})
	s.stopSpin = stop
	go func() {
		ticker := time.NewTicker(160 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s.spin++
				termbox.Interrupt()
			}
		}
	}()
}

func (s *screen) startLogin() {
	if s.app.Login == nil {
		s.loginErr = "未配置登录入口"
		return
	}
	s.loginLoading = true
	s.loginCh = make(chan loginResult, 1)
	stop := make(chan struct{})
	s.loginWait = stop
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				termbox.Interrupt()
			}
		}
	}()
	go func() {
		l, err := s.app.Login()
		s.loginCh <- loginResult{session: l, err: err}
		termbox.Interrupt()
	}()
}

func (s *screen) stopLoginWait() {
	if s.loginWait != nil {
		close(s.loginWait)
		s.loginWait = nil
	}
}

func (s *screen) startLoginTicker() {
	if s.stopLogin != nil {
		return
	}
	stop := make(chan struct{})
	s.stopLogin = stop
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				termbox.Interrupt()
			}
		}
	}()
}

func (s *screen) finishLogin() {
	err := s.login.Err()
	detail := s.login.ErrorText()
	s.login = nil
	if s.stopLogin != nil {
		close(s.stopLogin)
		s.stopLogin = nil
	}
	if err == nil {
		if s.app.OnLogin != nil {
			if e := s.app.OnLogin(); e != nil {
				s.loginErr = e.Error()
				return
			}
		}
		if s.loginOnly {
			s.loginOK = true
			s.quit = true
			return
		}
		s.catalog = true
		s.message = "登录成功，正在刷新书架…"
		s.initialRefresh = true
		s.startRefresh("正在读取书架…")
		return
	}
	if detail == "" {
		detail = "weread-omni 返回非零退出码"
	}
	help := weread.LoginFailureHelp(detail)
	if help == "" {
		help = "weread-omni 返回非零退出码"
	}
	s.loginErr = "登录失败或已取消，按 R 重试，Q 退出\n\n" + help
}

func (s *screen) applyItems(items []Item) {
	keep := ""
	if s.cursor >= 0 && s.cursor < len(s.items) {
		keep = s.items[s.cursor].ID
	}
	s.items = items
	if keep != "" {
		for i, item := range items {
			if item.ID == keep {
				s.cursor = i
				return
			}
		}
	}
	if s.cursor >= len(s.items) {
		s.cursor = max(0, len(s.items)-1)
	}
}

func (s *screen) openDetail() {
	if s.app.Detail == nil || len(s.items) == 0 || s.cursor >= len(s.items) {
		return
	}
	text := s.app.Detail(s.items[s.cursor])
	w, _ := termbox.Size()
	width := max(20, w-4)
	var lines []string
	for _, raw := range strings.Split(text, "\n") {
		lines = append(lines, wrapDisplay(raw, width)...)
	}
	s.detail = lines
	s.detailScroll = 0
}

func (s *screen) draw() {
	w, h := termbox.Size()
	termbox.Clear(termbox.ColorDefault, termbox.ColorDefault)
	if w < 50 || h < 10 {
		put(1, 1, "终端过小，请放大窗口", termbox.ColorRed, termbox.ColorDefault, 0)
		_ = termbox.Flush()
		return
	}
	if !s.catalog {
		s.drawLogin(w, h)
		_ = termbox.Flush()
		return
	}
	if s.detail != nil {
		s.drawDetail(w, h)
		_ = termbox.Flush()
		return
	}
	s.drawCatalog(w, h)
	_ = termbox.Flush()
}

func (s *screen) drawCatalog(w, h int) {
	title := s.app.Title
	if title == "" {
		title = "Kindle × 微信读书 同步工具"
	}
	put(centerX(title, w), 1, fit(title, w-2), termbox.ColorDefault, termbox.ColorDefault, termbox.AttrBold)
	inner := w - 2

	notesW, syncW, koW, kW := 4, 9, 8, 6
	fixed := notesW + syncW + koW + kW + 10
	avail := max(30, inner-fixed)
	titleW := max(20, int(float64(avail)*0.70))
	authorW := max(8, avail-titleW)
	header := joinColumns([]string{
		pad("书名", titleW), pad("作者", authorW),
		pad("KoReader", koW), pad("Kindle", kW),
		pad("笔记", notesW), pad("同步", syncW),
	})
	put(1, 3, fit(header, inner), termbox.ColorDefault, termbox.ColorDefault, termbox.AttrUnderline)
	visible := max(1, h-8)
	if s.cursor < s.offset {
		s.offset = s.cursor
	} else if s.cursor >= s.offset+visible {
		s.offset = s.cursor - visible + 1
	}
	for row, idx := 0, s.offset; idx < len(s.items) && row < visible; row, idx = row+1, idx+1 {
		item := s.items[idx]
		notes := "—"
		if item.Notes > 0 {
			notes = fmt.Sprint(item.Notes)
		}
		sync := "—"
		if item.Notes > 0 {
			if item.NewNotes == 0 {
				sync = "已同步"
			} else {
				sync = fmt.Sprintf("未同步%d", item.NewNotes)
			}
		}
		line := joinColumns([]string{
			pad(item.Title, titleW), pad(item.Author, authorW),
			center(mark(item.OnKOReader), koW), center(mark(item.OnShelf), kW),
			center(notes, notesW), center(sync, syncW),
		})
		attr := termbox.Attribute(0)
		if idx == s.cursor {
			attr = termbox.AttrReverse
		}
		put(1, 4+row, fit(line, inner), termbox.ColorDefault, termbox.ColorDefault, attr)
	}
	left := "↑↓选择  回车详情  W→KoReader  K→Kindle  S同步笔记  R刷新  Q退出"
	leftAttr := termbox.Attribute(0)
	if s.confirm != nil {
		left = s.confirm.label
		leftAttr = termbox.AttrBold
	} else if s.message != "" {
		left = s.message
		leftAttr = termbox.AttrBold
	}
	account := s.app.Account
	if account == "" {
		account = "微信读书未登录"
	}
	device := s.app.Device
	if device == "" {
		device = "USB未连接"
	}
	right := account + "  ·  " + device
	leftW := max(10, inner-runewidth.StringWidth(right)-2)
	put(1, h-3, fit(left, leftW), termbox.ColorDefault, termbox.ColorDefault, leftAttr)
	put(max(1, w-1-runewidth.StringWidth(right)), h-3, fit(right, inner), termbox.ColorDefault, termbox.ColorDefault, 0)
	frame(w, h)
	hsep(2, w)
	hsep(h-4, w)
}

func (s *screen) drawDetail(w, h int) {
	title := "图书详情"
	if s.cursor < len(s.items) {
		title += " · " + s.items[s.cursor].Title
	}
	put(1, 1, fit(title, w-3), termbox.ColorDefault, termbox.ColorDefault, termbox.AttrBold)
	visible := max(1, h-7)
	if s.detailScroll > max(0, len(s.detail)-visible) {
		s.detailScroll = max(0, len(s.detail)-visible)
	}
	for i := 0; i < visible && s.detailScroll+i < len(s.detail); i++ {
		put(1, 3+i, fit(s.detail[s.detailScroll+i], w-3), termbox.ColorDefault, termbox.ColorDefault, 0)
	}
	put(1, h-3, "↑↓ 滚动   Enter/Esc 返回", termbox.ColorDefault, termbox.ColorDefault, 0)
	frame(w, h)
	hsep(2, w)
	hsep(h-4, w)
}

func (s *screen) drawLogin(w, h int) {
	title := s.app.Title
	if title == "" {
		title = "Kindle × 微信读书 同步工具"
	}
	put(centerX(title, w), 1, fit(title, w-2), termbox.ColorDefault, termbox.ColorDefault, termbox.AttrBold)
	if s.login != nil {
		lines := s.login.QR()
		if len(lines) > 0 {
			top, bottom := 3, h-5
			start := top + max(0, (bottom-top+1-len(lines))/2)
			for i, line := range lines {
				if start+i <= bottom {
					put(centerX(line, w), start+i, fit(line, w-2), termbox.ColorDefault, termbox.ColorDefault, 0)
				}
			}
		} else {
			msg := "正在获取微信读书登录二维码…"
			put(centerX(msg, w), h/2, msg, termbox.ColorDefault, termbox.ColorDefault, 0)
		}
	} else if s.loginErr != "" {
		lines := wrapDisplay(s.loginErr, max(20, w-6))
		visible := max(1, h-9)
		if s.loginScroll > max(0, len(lines)-visible) {
			s.loginScroll = max(0, len(lines)-visible)
		}
		for i := 0; i < visible && s.loginScroll+i < len(lines); i++ {
			line := lines[s.loginScroll+i]
			attr := termbox.Attribute(0)
			if i == 0 {
				attr = termbox.AttrBold
			}
			put(centerX(line, w), 3+i, line, termbox.ColorDefault, termbox.ColorDefault, attr)
		}
	} else {
		msg := "正在启动 weread-omni 登录…"
		put(centerX(msg, w), h/2, msg, termbox.ColorDefault, termbox.ColorDefault, 0)
	}
	foot := "微信扫码登录，成功后自动继续   Q 退出"
	right := "微信读书未登录"
	leftW := max(10, w-2-runewidth.StringWidth(right)-2)
	put(1, h-3, fit(foot, leftW), termbox.ColorDefault, termbox.ColorDefault, 0)
	put(max(1, w-1-runewidth.StringWidth(right)), h-3, fit(right, w-2), termbox.ColorDefault, termbox.ColorDefault, 0)
	frame(w, h)
	hsep(2, w)
	hsep(h-4, w)
}
func frame(w, h int) {
	bottom := h - 2
	put(0, 0, "╔"+strings.Repeat("═", max(0, w-2))+"╗", termbox.ColorDefault, termbox.ColorDefault, 0)
	put(0, bottom, "╚"+strings.Repeat("═", max(0, w-2))+"╝", termbox.ColorDefault, termbox.ColorDefault, 0)
	for y := 1; y < bottom; y++ {
		put(0, y, "║", termbox.ColorDefault, termbox.ColorDefault, 0)
		put(w-1, y, "║", termbox.ColorDefault, termbox.ColorDefault, 0)
	}
}

func hsep(y, w int) {
	put(0, y, "╟"+strings.Repeat("─", max(0, w-2))+"╢", termbox.ColorDefault, termbox.ColorDefault, 0)
}

func statusColor(account, device string) termbox.Attribute {
	if strings.Contains(account, "未登录") || strings.Contains(device, "未连接") {
		return termbox.ColorYellow
	}
	return termbox.ColorGreen
}

func spinner(i int) string {
	frames := []string{"|", "/", "-", "\\"}
	return frames[i%len(frames)]
}

func mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "·"
}

func joinColumns(parts []string) string {
	return strings.Join(parts, "  ")
}

func pad(s string, width int) string {
	s = fit(s, width)
	return s + strings.Repeat(" ", max(0, width-runewidth.StringWidth(s)))
}

func center(s string, width int) string {
	s = fit(s, width)
	gap := max(0, width-runewidth.StringWidth(s))
	left := gap / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", gap-left)
}

// fit truncates by display cells and appends an ellipsis when needed.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= width {
		return s
	}
	var out strings.Builder
	used := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if used+rw > width-1 {
			break
		}
		out.WriteRune(r)
		used += rw
	}
	out.WriteString("…")
	return out.String()
}

func wrapDisplay(s string, width int) []string {
	if s == "" {
		return []string{""}
	}
	var lines []string
	var line []rune
	used := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if used+rw > width && used > 0 {
			lines = append(lines, string(line))
			line = nil
			used = 0
		}
		line = append(line, r)
		used += rw
	}
	if len(line) > 0 {
		lines = append(lines, string(line))
	}
	return lines
}

func centerX(s string, w int) int {
	return max(1, (w-runewidth.StringWidth(s))/2)
}

func put(x, y int, text string, fg, bg termbox.Attribute, attrs termbox.Attribute) {
	if y < 0 {
		return
	}
	for _, r := range text {
		if r == '\n' || r == '\r' || r == 0 {
			continue
		}
		termbox.SetCell(x, y, r, fg|attrs, bg)
		x += runewidth.RuneWidth(r)
	}
}

package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/kindle"
	"github.com/robinhoo1973/InkBridge/go/internal/library"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
	"github.com/robinhoo1973/InkBridge/go/internal/tui"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// Options is the CLI surface. It intentionally mirrors the Python flags that
// are already implemented in Go; notes/GUI/TUI are added phase by phase.
type Options struct {
	List        bool
	Download    []string
	Convert     []string
	Notes       []string
	PublicNotes []string
	Progress    []string
	BookInfo    string
	TUI         bool
	Plain       bool
	Foreground  bool
	Upload      bool
	Yes         bool
	DryRun      bool
	KeepMount   bool
	Root        string
	StateDir    string
	Settings    string
	Doctor      bool
	Login       bool
	GUI         bool
	CheckDeps   bool
	Install     bool
}

func (o Options) interactive() bool {
	return !o.List && o.Download == nil && o.Convert == nil && o.Notes == nil && o.PublicNotes == nil && o.Progress == nil && o.BookInfo == ""
}

// needsKindleRoot reports whether any selected command writes/reads the
// Kindle mount. --public-notes and --book-info alone are network-only.
// tuiNeedsLogin is the single login gate for the TUI: an explicit opt-out
// wins, otherwise the actual session decides. The probe App is only a
// shortcut; a mismatch falls back to the QR page via this same function.
func tuiNeedsLogin(hasSession bool) bool {
	return os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") != "1" && !hasSession
}

func needsKindleRoot(opts Options) bool {
	return opts.List || opts.Download != nil || opts.Convert != nil ||
		opts.Notes != nil || opts.Progress != nil
}

func guiAvailable() bool {
	if os.Getenv("INKBRIDGE_NO_GUI") == "1" {
		return false
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	return true
}

// Run executes the requested command and returns a process exit code.
func Run(opts Options) int {
	paths := config.Default()
	if opts.StateDir != "" {
		paths.StateDir = opts.StateDir
		paths.StageDir = filepath.Join(paths.StateDir, "azw3")
		paths.NotesDir = filepath.Join(paths.StateDir, "notes")
		paths.StateFile = filepath.Join(paths.StateDir, config.StateFileName)
		paths.Ledger = filepath.Join(paths.StateDir, config.LedgerFileName)
	}
	if opts.Login {
		if err := omni.Login(paths.StateDir); err != nil {
			if text := omni.ErrorText(err); text != "" {
				fmt.Fprintln(os.Stderr, text)
			} else {
				fmt.Fprintln(os.Stderr, err)
			}
			return 1
		}
		return 0
	}
	if opts.Install {
		fmt.Println("InkBridge 为纯 Go 运行时，无需安装 Calibre、Node 或 weread-omni。")
		return 0
	}
	if opts.CheckDeps {
		return runCheckDeps(paths)
	}
	if opts.Doctor {
		return runDoctor(paths)
	}
	tuiMode := opts.interactive() && (opts.TUI || (!opts.GUI && !opts.Plain && !guiAvailable()))
	loginDone := false
	if tuiMode {
		if !isTerminal() {
			fmt.Fprintln(os.Stderr, "当前没有终端，无法启动 TUI；请使用 --plain 或 --list")
			return 2
		}
		if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") != "1" {
			// Respect an explicit --settings or --root; otherwise fall back to
			// the native credential store, like the GUI startup path.
			probeSettings := opts.Settings
			if probeSettings == "" && opts.Root != "" {
				probeSettings = filepath.Join(opts.Root, "koreader", "settings", "weread.lua")
			}
			preSvc := service.Adopt("", paths,
				state.Load(paths.StateFile, map[string]any{"books": map[string]any{}}),
				state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}}), probeSettings, nil)
			// A valid stored session must skip the QR page, matching the GUI.
			if !preSvc.LoadStoredSession() {
				pre := &tui.App{
					Title: "Kindle × 微信读书 同步工具   v" + version.String(),
					Login: func() (*omni.LoginSession, error) { return preSvc.StartLogin() },
					OnLogin: func() error {
						preSvc.ReloadSession()
						if !preSvc.HasSession() {
							return fmt.Errorf("登录成功，但登录态加载失败；请重新扫码")
						}
						return nil
					},
				}
				if !tui.Login(pre) {
					return 1
				}
			}
		}
		loginDone = true
		if opts.Root == "" {
			if !tui.WaitKindle() {
				return 0
			}
		}
	}
	if opts.GUI || (opts.interactive() && !opts.TUI && !opts.Plain && guiAvailable()) {
		return launchGUI(opts, paths)
	}
	root := opts.Root
	mountedHere := false
	if root == "" {
		var err error
		root, mountedHere, err = kindle.EnsureMounted()
		if err != nil {
			// Pure read-only WeRead commands may run without a device. A mixed
			// invocation (eg. --convert pending --public-notes all) must still
			// fail here instead of running the device command on a fake root.
			if (opts.PublicNotes != nil || opts.BookInfo != "") && !needsKindleRoot(opts) {
				root = service.NoKindleRoot
			} else {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	} else {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			fmt.Fprintf(os.Stderr, "根目录不存在: %s\n", root)
			return 1
		}
	}
	if !opts.KeepMount && mountedHere {
		defer kindle.Unmount(root)
	}
	stateData := state.Load(paths.StateFile, map[string]any{"books": map[string]any{}})
	ledger := state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}})
	cfg := library.DefaultConfig(paths.StateDir)
	cfg.StageDir = paths.StageDir
	settings := opts.Settings
	if settings == "" {
		settings = filepath.Join(root, "koreader", "settings", "weread.lua")
	}
	session, sessionErr := weread.NewSession(settings)
	if sessionErr != nil {
		fmt.Fprintln(os.Stderr, sessionErr)
		session = nil
	}
	if session != nil {
		session.EnsureAuth()
	}

	if opts.List {
		return runList(root, stateData, ledger, session, cfg)
	}
	if opts.Download != nil {
		return runDownload(root, paths.StateDir, stateData, session, opts)
	}
	if opts.Convert != nil {
		return runConvert(root, paths, stateData, ledger, session, cfg, opts)
	}
	if opts.Notes != nil {
		return runNotes(root, paths, stateData, ledger, settings, opts)
	}
	if opts.PublicNotes != nil {
		return runPublicNotes(root, paths, stateData, ledger, session, opts)
	}
	if opts.Progress != nil {
		return runProgress(root, paths, stateData, ledger, session, cfg, opts)
	}
	if opts.BookInfo != "" {
		return runBookInfo(root, paths, stateData, ledger, session, opts.BookInfo)
	}
	if opts.Plain && opts.interactive() {
		if !isTerminal() {
			return runList(root, stateData, ledger, session, cfg)
		}
		return runPlainMenu(root, paths, stateData, ledger, session, settings, cfg)
	}
	if opts.TUI || (opts.interactive() && !opts.Plain) {
		return runTUI(root, paths, stateData, ledger, session, settings, opts, loginDone)
	}
	fmt.Println("没有可执行的界面；请使用 --tui、--plain 或 --list")
	return 2
}

func runPlainMenu(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, settings string, cfg library.Config) int {
	reader := bufio.NewReader(os.Stdin)
	for {
		_ = runList(root, stateData, ledger, session, cfg)
		fmt.Print("\n1 下载缺失  2 转换待处理  3 同步全部笔记  4 刷新  0 退出 > ")
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			return 0
		}
		switch strings.TrimSpace(line) {
		case "1":
			runDownload(root, paths.StateDir, stateData, session, Options{Download: []string{"missing"}, Root: root})
		case "2":
			runConvert(root, paths, stateData, ledger, session, cfg, Options{Convert: []string{"pending"}})
		case "3":
			runNotes(root, paths, stateData, ledger, settings, Options{Notes: []string{"all"}, Upload: true, Root: root})
		case "4":
			stateData = state.Load(paths.StateFile, map[string]any{"books": map[string]any{}})
			ledger = state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}})
		case "0", "q", "Q":
			return 0
		default:
			fmt.Println("请输入 0-4")
		}
	}
}

func runTUI(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, settings string, opts Options, loginDone bool) int {
	svc := service.Adopt(root, paths, stateData, ledger, settings, session)
	var app *tui.App
	build := func() ([]tui.Item, error) {
		catalog, err := svc.Catalog(true)
		if err != nil {
			return nil, err
		}
		items := make([]tui.Item, 0, len(catalog))
		for _, b := range catalog {
			items = append(items, tui.Item{
				ID: b.BookID, Title: b.Title, Author: b.Author, Status: b.Status,
				Notes: b.NotesCount, NewNotes: len(b.NewNotes),
				OnShelf: b.Shelf != "", Data: b,
			})
		}
		if app != nil {
			app.Account = accountLabel(svc)
		}
		return items, nil
	}
	items := []tui.Item{}
	if loginDone || os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1" {
		built, err := build()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			built, _ = func() ([]tui.Item, error) {
				catalog, _ := svc.Catalog(false)
				out := make([]tui.Item, 0, len(catalog))
				for _, b := range catalog {
					out = append(out, tui.Item{
						ID: b.BookID, Title: b.Title, Author: b.Author, Status: b.Status,
						Notes: b.NotesCount, NewNotes: len(b.NewNotes),
						OnShelf: b.Shelf != "", Data: b,
					})
				}
				return out, nil
			}()
		}
		items = built
	}
	book := func(item tui.Item) *model.Book {
		b, _ := item.Data.(*model.Book)
		if b == nil {
			return nil
		}
		copied := *b
		return &copied
	}
	app = &tui.App{
		Title:   "Kindle × 微信读书 同步工具   v" + version.String(),
		Account: accountLabel(svc),
		Device:  deviceLabel(svc),
		Items:   items,
		Refresh: build,
		NeedsLogin: func() bool {
			// Judge by the session the TUI will actually use, not by the probe
			// App or a pre-login flag. A probe false positive must still fall
			// back to the QR page instead of entering an unauthenticated shelf.
			return tuiNeedsLogin(svc.HasSession())
		},
		Login: func() (*omni.LoginSession, error) {
			return svc.StartLogin()
		},
		OnLogin: func() error {
			svc.ReloadSession()
			if !svc.HasSession() {
				return fmt.Errorf("登录成功，但登录态加载失败；请重新扫码")
			}
			app.Account = accountLabel(svc)
			return nil
		},
		Download: func(item tui.Item) error {
			b := book(item)
			if b == nil {
				return fmt.Errorf("无效书目")
			}
			_, err := svc.Download(context.Background(), b, nil)
			return err
		},
		Convert: func(item tui.Item) error {
			b := book(item)
			if b == nil {
				return fmt.Errorf("无效书目")
			}
			if svc.RootPath() == "" {
				return svc.PrepareKindle(context.Background(), b)
			}
			if b.EPUBPath == "" {
				if _, err := svc.Download(context.Background(), b, nil); err != nil {
					return err
				}
			}
			return svc.Convert(context.Background(), b, nil)
		},
		Notes: func(item tui.Item) error {
			b := book(item)
			if b == nil {
				return fmt.Errorf("无效书目")
			}
			if b.Shelf == "" {
				return fmt.Errorf("Kindle 原生书架没有该书；先推送到 Kindle")
			}
			if b.EPUBPath == "" {
				return fmt.Errorf("缺少 EPUB，无法定位笔记章节")
			}
			if len(b.NewNotes) == 0 {
				return fmt.Errorf("没有新笔记")
			}
			_, records, err := svc.Notes(b)
			if err != nil {
				return err
			}
			if !omni.LoggedIn(paths.StateDir) {
				return nil
			}
			_, _, failed, err := svc.Upload(b, records)
			if err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("%d 条笔记上传失败", failed)
			}
			return nil
		},
		Detail: func(item tui.Item) string {
			return tuiBookDetail(item) + tuiPublicNotices(svc, book(item))
		},
	}
	if err := tui.Run(app); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return 0
}

func accountLabel(svc *service.App) string {
	if svc.HasSession() {
		return "微信读书已登录"
	}
	return "微信读书未登录"
}

func deviceLabel(svc *service.App) string {
	if svc.RootPath() != "" {
		return "USB已连接"
	}
	return "USB未连接"
}

func tuiBookDetail(item tui.Item) string {
	b, _ := item.Data.(*model.Book)
	if b == nil {
		return item.Title + "\n\n" + item.Status
	}
	var sb strings.Builder
	sb.WriteString("书名：" + b.Title + "\n")
	author := b.Author
	if author == "" {
		author = "—"
	}
	sb.WriteString("作者：" + author + "\n")
	sb.WriteString("bookId：" + b.BookID + "\n")
	sb.WriteString(fmt.Sprintf("格式：%s    来源：%s\n\n", firstNonEmpty(b.Format, "?"), firstNonEmpty(b.Source, "?")))
	sb.WriteString(fmt.Sprintf("W 微信读书 ：%s\n", boolTextDetail(b.InWeRead, "✓ 在书架", "· 不在网络书架")))
	if b.EPUBPath != "" {
		sb.WriteString("EPUB：" + b.EPUBPath + "\n")
	}
	sb.WriteString(fmt.Sprintf("K Kindle   ：%s\n", b.Status))
	if b.Shelf != "" {
		sb.WriteString("Kindle 文件：" + b.Shelf + "\n")
	}
	if b.Staged != "" {
		exists := "（无）"
		if _, err := os.Stat(b.Staged); err == nil {
			exists = "（存在）"
		}
		sb.WriteString("转换暂存：" + b.Staged + exists + "\n")
	}
	if b.ReadingProgress > 0 || b.ReadingUpdated > 0 {
		sb.WriteString(fmt.Sprintf("微信读书进度：%d%%\n", b.ReadingProgress))
	}
	sb.WriteString(fmt.Sprintf("\nKindle 笔记：%d 条，新增 %d 条\n", b.NotesCount, len(b.NewNotes)))
	if b.NotesCount > 0 {
		if len(b.NewNotes) == 0 {
			sb.WriteString("同步状态：已同步\n")
		} else {
			sb.WriteString(fmt.Sprintf("同步状态：未同步 %d 条\n", len(b.NewNotes)))
		}
	}
	if len(b.NewNotes) > 0 {
		sb.WriteString("\n待同步条目：\n")
		for i, c := range b.NewNotes {
			if i >= 6 {
				sb.WriteString(fmt.Sprintf("  … 另有 %d 条\n", len(b.NewNotes)-6))
				break
			}
			text := []rune(c.Text)
			if len(text) > 36 {
				text = text[:36]
			}
			sb.WriteString("  - " + string(text) + "\n")
		}
	}
	return sb.String()
}

// publicNoteText combines a public highlight with the reader's thought. The
// thought lives in Note; showing only Text hid every comment from CLI/TUI.
func publicNoteText(a model.Annotation) string {
	text := strings.TrimSpace(a.Text)
	note := strings.TrimSpace(a.Note)
	switch {
	case text != "" && note != "":
		return text + " —— " + note
	case note != "":
		return note
	default:
		return text
	}
}

func tuiPublicNotices(svc *service.App, b *model.Book) string {
	if svc == nil || b == nil {
		return ""
	}
	public, err := svc.CachedPublicNotes(b)
	if err != nil || len(public) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\n书友公开内容：%d 条（只读，来自本地缓存）\n", len(public)))
	for i, a := range public {
		if i >= 8 {
			sb.WriteString(fmt.Sprintf("  … 另有 %d 条，运行 --public-notes 查看/导出\n", len(public)-8))
			break
		}
		text := publicNoteText(a)
		if text == "" {
			text = "（无正文）"
		}
		r := []rune(text)
		if len(r) > 52 {
			text = string(r[:52]) + "…"
		}
		like := ""
		if a.Users > 0 {
			like = fmt.Sprintf(" · %d 人划线", a.Users)
		} else if a.Likes > 0 {
			like = fmt.Sprintf(" · %d 赞", a.Likes)
		}
		sb.WriteString(fmt.Sprintf("  - %s%s\n", text, like))
	}
	return sb.String()
}

func runBookInfo(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, bookID string) int {
	if session == nil {
		fmt.Fprintln(os.Stderr, "微信读书登录态不可用，无法读取书籍简介")
		return 2
	}
	app := service.Adopt(root, paths, stateData, ledger, "", session)
	info, err := app.RefreshBookInfo(context.Background(), &model.Book{BookID: bookID})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("书名：%s\n作者：%s\n译者：%s\n分类：%s\n出版：%s %s\n字数：%d\n评分：%.1f（%d 人）\n简介：\n%s\n",
		info.Title, info.Author, info.Translator, info.Category,
		info.Publisher, info.PublishTime, info.WordCount, info.Rating, info.RatingCount, info.Intro)
	return 0
}

func runPublicNotes(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, opts Options) int {
	if session == nil {
		fmt.Fprintln(os.Stderr, "微信读书登录态不可用，无法拉取书友公开内容")
		return 2
	}
	cfg := library.DefaultConfig(paths.StateDir)
	books, remote, _, err := library.RefreshLibrary(root, stateData, ledger, session, cfg, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, weread.LoginFailureHelp(err.Error()))
		return 1
	}
	catalog := library.BuildCatalog(root, books, remote, cfg)
	var remoteOnly []*model.Book
	for _, b := range catalog {
		if b.InWeRead {
			remoteOnly = append(remoteOnly, b)
		}
	}
	chosen := selectBooks(remoteOnly, opts.PublicNotes)
	if len(chosen) == 0 {
		fmt.Println("没有匹配的微信读书书目")
		return 0
	}
	if opts.DryRun {
		for _, b := range chosen {
			fmt.Printf("[dry-run] 将拉取书友公开内容: %s\n", b.Title)
		}
		return 0
	}
	app := service.Adopt(root, paths, stateData, ledger, "", session)
	failed := false
	for _, b := range chosen {
		public, err := app.PullPublicNotes(context.Background(), b)
		if err != nil && len(public) == 0 {
			fmt.Fprintf(os.Stderr, "拉取失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		fmt.Printf("%s: 书友公开内容 %d 条\n", b.Title, len(public))
		if err != nil {
			fmt.Fprintf(os.Stderr, "  部分失败: %v\n", err)
		}
		for i, a := range public {
			if i >= 10 {
				fmt.Printf("  … 另有 %d 条\n", len(public)-10)
				break
			}
			text := publicNoteText(a)
			r := []rune(text)
			if len(r) > 64 {
				text = string(r[:64]) + "…"
			}
			fmt.Printf("  - [%s] %s\n", a.OwnerLabel(), text)
		}
	}
	return boolExit(failed)
}

func runProgress(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, cfg library.Config, opts Options) int {
	if session == nil {
		fmt.Fprintln(os.Stderr, "微信读书登录态不可用，无法同步阅读进度")
		return 2
	}
	books, remote, _, err := library.RefreshLibrary(root, stateData, ledger, session, cfg, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, weread.LoginFailureHelp(err.Error()))
		return 1
	}
	catalog := library.BuildCatalog(root, books, remote, cfg)
	chosen := selectBooks(catalog, opts.Progress)
	if len(chosen) == 0 {
		fmt.Println("没有匹配的微信读书书目")
		return 0
	}
	app := service.Adopt(root, paths, stateData, ledger, "", session)
	failed := false
	for _, b := range chosen {
		if b.Shelf == "" {
			fmt.Fprintf(os.Stderr, "Kindle 上没有《%s》的 AZW3\n", b.Title)
			failed = true
			continue
		}
		plan, err := app.KindleProgressPlan(context.Background(), b)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取进度失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		current := "未找到云端进度"
		if plan.Current != nil {
			current = fmt.Sprintf("%d%%（第 %d 章，偏移 %d）", plan.Current.Progress, plan.Current.ChapterIndex+1, plan.Current.ChapterOffset)
		}
		fmt.Printf("%s\n  Kindle 位置 %d → 第 %d 章 %s，偏移 %d，约 %d%%\n  云端当前：%s\n",
			b.Title, plan.Mapped.KindlePosition, plan.Mapped.ChapterIndex+1, plan.Mapped.ChapterTitle,
			plan.Mapped.ChapterOffset, plan.Mapped.Progress, current)
		if plan.Current != nil && plan.Target.Progress < plan.Current.Progress {
			fmt.Println("  注意：微信读书可能保留更高的历史进度百分比，只更新当前章节位置")
		}
		if opts.DryRun {
			fmt.Println("  [dry-run] 不写入")
			continue
		}
		if !opts.Yes {
			fmt.Println("  未写入；确认后加 --yes 执行")
			continue
		}
		if _, err := app.PushKindleProgress(context.Background(), b, true); err != nil {
			fmt.Fprintf(os.Stderr, "写入进度失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		fmt.Println("  已写入并回读校验通过")
	}
	return boolExit(failed)
}

func boolTextDetail(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

func markBool(ok bool) string {
	if ok {
		return "✓"
	}
	return "·"
}

func runDoctor(paths config.Paths) int {
	fmt.Println("inkbridge Go 环境检查")
	part, found := kindle.FindPartition()
	ok := found
	fmt.Printf("  [%s] Kindle 分区: %s\n", okMark(found), partitionText(part, found))

	var root string
	if found {
		mounted, mountedHere, err := kindle.EnsureMounted()
		if err != nil {
			ok = false
			fmt.Printf("  [FAIL] 挂载 Kindle: %v\n", err)
		} else {
			root = mounted
			if mountedHere {
				defer kindle.Unmount(root)
			}
			fmt.Printf("  [OK] Kindle 挂载点: %s\n", root)
		}
	}
	if root != "" {
		if info, err := os.Stat(paths.ClipFile(root)); err == nil && !info.IsDir() {
			fmt.Printf("  [OK] My Clippings.txt: %s\n", paths.ClipFile(root))
		} else {
			ok = false
			fmt.Printf("  [FAIL] My Clippings.txt: %s（缺失）\n", paths.ClipFile(root))
		}
	}

	hasCredentials := omni.LoggedIn(paths.StateDir) || weread.EinkTokens() != nil
	fmt.Printf("  [%s] 微信读书登录: %s\n", okMark(hasCredentials), boolText(hasCredentials))
	ok = ok && hasCredentials
	fmt.Printf("  [%s] 微信读书凭据: %s\n", okMark(hasCredentials), boolText(hasCredentials))
	return boolExit(!ok)
}

func runCheckDeps(_ config.Paths) int {
	fmt.Println("  [OK] 纯 Go 运行时：无 Calibre、Node、weread-omni 外部依赖")
	return 0
}

func okMark(ok bool) string {
	if ok {
		return "OK"
	}
	return "FAIL"
}

func partitionText(p kindle.Partition, ok bool) string {
	if !ok {
		return "未发现"
	}
	return p.Mount
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func boolText(v bool) string {
	if v {
		return "可用"
	}
	return "未登录"
}

func runList(root string, stateData, ledger map[string]any, session *weread.Session, cfg library.Config) int {
	var books, remote []*model.Book
	var fetchErr error
	if session != nil {
		books, remote, _, fetchErr = library.RefreshLibrary(root, stateData, ledger, session, cfg, true)
	} else {
		books = library.ScanBooks(root, stateData, cfg)
	}
	if fetchErr != nil {
		fmt.Fprintln(os.Stderr, weread.LoginFailureHelp(fetchErr.Error()))
	}
	catalog := library.BuildCatalog(root, books, remote, cfg)
	fmt.Printf("微信读书 %d 本 | 本地 %d 本\n", countInWeRead(catalog), len(books))
	for _, b := range catalog {
		fmt.Printf("  %-32s  %-12s  K:%s  笔记:%d  %s\n",
			b.Title, b.Author, mark(b.Shelf != ""), b.NotesCount, b.Status)
	}
	return 0
}

func runDownload(root, stateDir string, stateData map[string]any, session *weread.Session, opts Options) int {
	if session == nil {
		fmt.Fprintln(os.Stderr, "微信读书登录态不可用，无法下载")
		return 2
	}
	if len(opts.Download) == 0 {
		fmt.Fprintln(os.Stderr, "--download 需要参数: all/missing 或 ID/书名")
		return 2
	}
	shelf, err := weread.FetchShelfBooks(session)
	if err != nil {
		fmt.Fprintln(os.Stderr, weread.LoginFailureHelp(err.Error()))
		return 1
	}
	cfg := library.DefaultConfig(stateDir)
	cfg.StageDir = filepath.Join(stateDir, "azw3")
	local := library.ScanBooks(root, stateData, cfg)
	have := map[string]bool{}
	for _, b := range local {
		if b.EPUBPath != "" {
			have[b.BookID] = true
		}
	}
	missing := shelf[:0]
	for _, b := range shelf {
		if !have[b.BookID] {
			missing = append(missing, b)
		}
	}
	shelf = missing
	chosen := selectBooks(shelf, opts.Download)
	if len(chosen) == 0 {
		fmt.Println("网络书架没有匹配的书。")
		return 0
	}
	paths := config.Default()
	paths.StateDir = stateDir
	paths.StageDir = filepath.Join(stateDir, "azw3")
	paths.NotesDir = filepath.Join(stateDir, "notes")
	paths.StateFile = filepath.Join(stateDir, config.StateFileName)
	paths.Ledger = filepath.Join(stateDir, config.LedgerFileName)
	ledger := state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}})
	app := service.Adopt(root, paths, stateData, ledger, "", session)
	progress := func(done, total int, label string) {
		fmt.Printf("\r  下载 %d/%d %s", done, total, label)
		if done == total {
			fmt.Println()
		}
	}
	failed := false
	for _, b := range chosen {
		if opts.DryRun {
			fmt.Printf("[dry-run] 将下载: %s (%s)\n", b.Title, b.Format)
			continue
		}
		fmt.Printf("下载微信读书 EPUB: %s ...\n", b.Title)
		if _, err := app.Download(context.Background(), b, progress); err != nil {
			fmt.Fprintf(os.Stderr, "下载失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		fmt.Printf("已生成基础 EPUB 与内嵌笔记 EPUB: %s\n", b.Title)
	}
	if !opts.DryRun {
		if err := app.SaveState(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
		}
	}
	return boolExit(failed)
}

func runNotes(root string, paths config.Paths, stateData, ledger map[string]any, settings string, opts Options) int {
	if len(opts.Notes) == 0 {
		fmt.Fprintln(os.Stderr, "--notes 需要参数: all 或 ID/书名")
		return 2
	}
	cfg := library.DefaultConfig(paths.StateDir)
	books := library.ScanBooks(root, stateData, cfg)
	clips, err := clippings.ReadFile(paths.ClipFile(root))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	library.AttachNotes(books, clips, ledger)
	var shelf []*model.Book
	for _, b := range books {
		if b.Shelf != "" && len(b.NewNotes) > 0 {
			shelf = append(shelf, b)
		}
	}
	chosen := selectBooks(shelf, opts.Notes)
	if len(chosen) == 0 {
		fmt.Println("没有可同步的 Kindle 笔记")
		return 0
	}
	if opts.Upload && !opts.DryRun && !omni.LoggedIn(paths.StateDir) {
		if err := omni.Login(paths.StateDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	failed := false
	for _, b := range chosen {
		if opts.DryRun {
			fmt.Printf("[dry-run] 将导出 %d 条笔记: %s\n", len(b.NewNotes), b.Title)
			continue
		}
		records := notes.Extract(b)
		out, err := notes.WriteFiles(paths.NotesDir, b, records)
		if err != nil {
			fmt.Fprintf(os.Stderr, "写入笔记失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		fmt.Printf("%s: 新笔记 %d 条 -> %s\n", b.Title, len(records), out)
		if opts.Upload && !opts.DryRun {
			ok, skipped, failedCount, uploadErr := omni.Upload(paths.StateDir, settings, b, records, ledger, func() error {
				return state.Save(paths.Ledger, ledger)
			})
			if uploadErr != nil {
				fmt.Fprintf(os.Stderr, "  上传失败 %s: %v\n", b.Title, uploadErr)
				failed = true
				continue
			}
			fmt.Printf("  上传结果: 成功 %d，跳过 %d，失败 %d\n", ok, skipped, failedCount)
			if failedCount > 0 {
				failed = true
			}
		}
	}
	if err := state.Save(paths.Ledger, ledger); err != nil {
		fmt.Fprintln(os.Stderr, err)
		failed = true
	}
	return boolExit(failed)
}

func runConvert(root string, paths config.Paths, stateData, ledger map[string]any, session *weread.Session, cfg library.Config, opts Options) int {
	if len(opts.Convert) == 0 {
		fmt.Fprintln(os.Stderr, "--convert 需要参数: all 或 ID/书名")
		return 2
	}
	books := library.ScanBooks(root, stateData, cfg)
	var pending []*model.Book
	for _, b := range books {
		if b.Stale || b.Status == "待转换" || b.Status == "有更新" || b.Status == "已转换待复制" {
			pending = append(pending, b)
		}
	}
	chosen := selectBooks(pending, opts.Convert)
	if len(chosen) == 0 {
		fmt.Println("没有需要转换的书。")
		return 0
	}
	failed := false
	for _, b := range chosen {
		if opts.DryRun {
			fmt.Printf("[dry-run] 将转换并复制: %s\n", b.Title)
			continue
		}
		if b.Stale {
			// The service can rebuild from the cached base EPUB without a
			// session; only a truly missing base requires the network.
			app := service.Adopt(root, paths, stateData, ledger, "", session)
			if _, err := app.Download(context.Background(), b, nil); err != nil {
				if b.EPUBPath == "" {
					fmt.Fprintf(os.Stderr, "重建 EPUB 失败 %s: %v\n", b.Title, err)
					failed = true
					continue
				}
				// Local-only/off-shelf books cannot be rebuilt; convert
				// whatever EPUB still exists rather than aborting.
				fmt.Fprintf(os.Stderr, "重建 EPUB 失败，改用现有 EPUB %s: %v\n", b.Title, err)
			}
		}
		if err := convert.ConvertAndCopy(context.Background(), b, root, stateData); err != nil {
			fmt.Fprintf(os.Stderr, "处理失败 %s: %v\n", b.Title, err)
			failed = true
		}
	}
	if err := state.Save(filepath.Join(cfg.StateDir, "state.json"), stateData); err != nil {
		fmt.Fprintln(os.Stderr, err)
		failed = true
	}
	return boolExit(failed)
}

func selectBooks(books []*model.Book, selectors []string) []*model.Book {
	if len(selectors) == 1 && (selectors[0] == "all" || selectors[0] == "missing" || selectors[0] == "pending") {
		return books
	}
	var out []*model.Book
	for _, sel := range selectors {
		for _, b := range books {
			if b.BookID == sel || strings.Contains(b.Title, sel) {
				out = append(out, b)
				break
			}
		}
	}
	return out
}

func mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "·"
}

func countInWeRead(books []*model.Book) int {
	n := 0
	for _, b := range books {
		if b.InWeRead {
			n++
		}
	}
	return n
}

func boolExit(failed bool) int {
	if failed {
		return 1
	}
	return 0
}

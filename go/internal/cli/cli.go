package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/deps"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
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
	List       bool
	Download   []string
	Convert    []string
	Notes      []string
	TUI        bool
	Plain      bool
	Foreground bool
	Upload     bool
	DryRun     bool
	KeepMount  bool
	Root       string
	StateDir   string
	Settings   string
	Doctor     bool
	Login      bool
	GUI        bool
	CheckDeps  bool
	Install    bool
}

func (o Options) interactive() bool {
	return !o.List && o.Download == nil && o.Convert == nil && o.Notes == nil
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
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if opts.Install {
		if err := deps.Install(paths); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return runCheckDeps(paths)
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
			preSvc := service.Adopt("", paths,
				state.Load(paths.StateFile, map[string]any{"books": map[string]any{}}),
				state.Load(paths.Ledger, map[string]any{"annotations": map[string]any{}}), "", nil)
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
			fmt.Fprintln(os.Stderr, err)
			return 1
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
		return runConvert(root, stateData, cfg, opts)
	}
	if opts.Notes != nil {
		return runNotes(root, paths, stateData, ledger, settings, opts)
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
			runConvert(root, stateData, cfg, Options{Convert: []string{"pending"}})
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
				OnShelf: b.Shelf != "", OnKOReader: b.OnKOReader, Data: b,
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
						OnShelf: b.Shelf != "", OnKOReader: b.OnKOReader, Data: b,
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
			return !loginDone && os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") != "1"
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
			return tuiBookDetail(item)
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
	sb.WriteString(fmt.Sprintf("O KoReader ：%s\n", boolTextDetail(b.OnKOReader, "已缓存", "未下载")))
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
		cache := paths.CacheDir(root)
		if info, err := os.Stat(cache); err == nil && info.IsDir() {
			fmt.Printf("  [OK] KOReader 缓存: %s\n", cache)
		} else {
			ok = false
			fmt.Printf("  [FAIL] KOReader 缓存: %s（缺失）\n", cache)
		}
		if info, err := os.Stat(paths.ClipFile(root)); err == nil && !info.IsDir() {
			fmt.Printf("  [OK] My Clippings.txt: %s\n", paths.ClipFile(root))
		} else {
			ok = false
			fmt.Printf("  [FAIL] My Clippings.txt: %s（缺失）\n", paths.ClipFile(root))
		}
	}

	for _, status := range deps.Statuses(paths) {
		fmt.Printf("  [%s] %s: %s\n", okMark(status.OK), status.Label, status.Detail)
		ok = ok && status.OK
	}
	omniPath := omni.Find(paths.StateDir)
	if omniPath != "" {
		loggedIn := omni.LoggedIn(paths.StateDir)
		fmt.Printf("  [%s] weread-omni 登录: %s\n", okMark(loggedIn), boolText(loggedIn))
		ok = ok && loggedIn
	}
	hasTokens := weread.EinkTokens() != nil
	fmt.Printf("  [%s] weread 登录令牌: %s\n", okMark(hasTokens), boolText(hasTokens))
	return boolExit(!ok)
}

func runCheckDeps(paths config.Paths) int {
	ok := true
	for _, status := range deps.Statuses(paths) {
		mark := "OK"
		if !status.OK {
			mark = "MISS"
			ok = false
		}
		fmt.Printf("  [%s] %s: %s\n", mark, status.Label, status.Detail)
	}
	return boolExit(!ok)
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
		fmt.Printf("  %-32s  %-12s  K:%s  O:%s  笔记:%d  %s\n",
			b.Title, b.Author, mark(b.Shelf != ""), mark(b.OnKOReader), b.NotesCount, b.Status)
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
	failed := false
	for _, b := range chosen {
		if opts.DryRun {
			fmt.Printf("[dry-run] 将下载: %s (%s)\n", b.Title, b.Format)
			continue
		}
		targetDir := filepath.Join(stateDir, "epub", b.BookID)
		if _, err := os.Stat(filepath.Join(root, "koreader")); err == nil {
			targetDir = filepath.Join(root, "koreader", "weread", "cache", b.BookID)
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
			continue
		}
		out := filepath.Join(targetDir, convert.FatName(b.Title)+" - full.epub")
		fmt.Printf("下载微信读书 EPUB: %s ...\n", b.Title)
		err := epub.BuildFromWeRead(session, b.BookID, b.Title, b.Author, out, epub.Options{
			Progress: func(done, total int, label string) {
				fmt.Printf("\r  下载 %d/%d %s", done, total, label)
				if done == total {
					fmt.Println()
				}
			},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "下载失败 %s: %v\n", b.Title, err)
			failed = true
			continue
		}
		b.EPUBPath = out
		b.CacheDir = targetDir
		b.OnKOReader = strings.Contains(targetDir, "koreader")
		b.Status = "待转换"
		if err := state.Save(filepath.Join(targetDir, "metadata.json"), map[string]any{
			"book_id": b.BookID, "title": b.Title, "author": b.Author,
			"format": "epub", "cached_full_book": out, "cached_file": out,
			"cached_chapters": map[string]any{}, "source": "weread-network",
			"downloaded_at": time.Now().Unix(),
		}); err != nil {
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
			ok, skipped, failedCount := omni.Upload(paths.StateDir, settings, b, records, ledger, func() error {
				return state.Save(paths.Ledger, ledger)
			})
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

func runConvert(root string, stateData map[string]any, cfg library.Config, opts Options) int {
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

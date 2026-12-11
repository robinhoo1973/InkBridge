package gui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
)

func newTestUI(t *testing.T) *ui {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "kindle")
	if err := os.MkdirAll(filepath.Join(root, "documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
	svc := service.Adopt(root, paths,
		map[string]any{"books": map[string]any{}},
		map[string]any{"annotations": map[string]any{}}, "", nil)
	// Adopt opens the SQLite cache; the handle must be closed before the
	// testing package removes the temp dir (Windows cannot delete open files).
	t.Cleanup(svc.Close)
	a := test.NewApp()
	t.Cleanup(a.Quit)
	ui := newUI(a, a.NewWindow("InkBridge"), svc)
	t.Cleanup(func() {
		if ui.detail == nil {
			return
		}
		// Invalidate pending loads, then wait for their fyne.Do callbacks so
		// they cannot touch Fyne's font map during the next test.
		ui.detail.gen.Add(1)
		ui.detail.wg.Wait()
	})
	return ui
}

func TestQRImage(t *testing.T) {
	img := qrImage([]string{"█▀", "▄ "})
	if img == nil {
		t.Fatal("nil QR image")
	}
	if got := img.Bounds().Dx(); got != (2+8)*4 {
		t.Fatalf("QR width = %d", got)
	}
	// Top-left module is dark after the 4-module quiet zone.
	r, g, b, _ := img.At(4*4+1, 4*4+1).RGBA()
	if r != 0 || g != 0 || b != 0 {
		t.Fatalf("expected black module, got %d %d %d", r, g, b)
	}
}

func TestAppIconPNG(t *testing.T) {
	res := appIcon()
	if res == nil {
		t.Fatal("nil icon")
	}
	img, err := png.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
		t.Fatalf("icon bounds = %v", img.Bounds())
	}
}

func TestTrayIconPNG(t *testing.T) {
	if len(trayIconPNG) == 0 {
		t.Fatal("missing embedded tray icon")
	}
	img, err := png.Decode(bytes.NewReader(trayIconPNG))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("tray icon bounds = %v", img.Bounds())
	}
}

func TestWindowIconPNG(t *testing.T) {
	if len(windowIconPNG) == 0 {
		t.Fatal("missing embedded window icon")
	}
	img, err := png.Decode(bytes.NewReader(windowIconPNG))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 128 || img.Bounds().Dy() != 128 {
		t.Fatalf("window icon bounds = %v", img.Bounds())
	}
}

func TestInkThemeColors(t *testing.T) {
	dark := newInkTheme(theme.VariantDark)
	if dark.Color(theme.ColorNameBackground, theme.VariantDark) == nil {
		t.Fatal("nil background")
	}
	if dark.Color(theme.ColorNamePrimary, theme.VariantDark) == nil {
		t.Fatal("nil primary")
	}
	if _, ok := dark.Color(theme.ColorNameBackground, theme.VariantDark).(interface {
		RGBA() (uint32, uint32, uint32, uint32)
	}); !ok {
		t.Fatal("background is not a color")
	}
}

func TestUIBuildsCatalogFiltersAndSelection(t *testing.T) {
	u := newTestUI(t)
	if u.root == nil || u.grid == nil || u.search == nil {
		t.Fatal("UI was not built")
	}
	root := u.svc.RootPath()
	if err := os.WriteFile(filepath.Join(root, "documents", "三体.azw3"), []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	books := []*model.Book{
		{
			BookID: "b1", Title: "三体", Author: "刘慈欣", Status: "已转换",
			OnUSBCache: true, InWeRead: true, NotesCount: 1,
			WereadNotes: 2, PublicNotes: 3, HotNotes: 1, FriendNotes: 3, LocalNotes: 2, LocalPublicNotes: 1,
			EPUBPath:  filepath.Join(root, "koreader", "weread", "cache", "b1", "三体 - full.epub"),
			Shelf:     filepath.Join(root, "documents", "三体.azw3"),
			LocalAZW3: true,
			NewNotes:  []*model.Clipping{{Text: "笔记"}},
		},
		{BookID: "b2", Title: "活着", Author: "余华", Status: "待转换"},
	}
	u.applyCatalog(books)
	if len(u.cards) != 2 || len(u.grid.Objects) != 2 {
		t.Fatalf("cards = %d, grid = %d", len(u.cards), len(u.grid.Objects))
	}

	u.search.SetText("三体")
	u.renderCatalog()
	if len(u.cards) != 1 || u.cards["b1"] == nil {
		t.Fatalf("filtered cards = %#v", u.cards)
	}
	if u.empty.Visible() {
		t.Fatal("empty state shown for a matching query")
	}

	u.search.SetText("不存在的书")
	u.renderCatalog()
	if len(u.cards) != 0 || !u.empty.Visible() {
		t.Fatal("empty state not shown for a missing query")
	}

	u.search.SetText("")
	u.renderCatalog()
	u.selectBook(books[0])
	card := u.cards["b1"]
	if card == nil {
		t.Fatal("selected card missing")
	}
	if !hasLocal(card.book) {
		t.Fatal("local AZW3 not detected")
	}
	if card.download.Visible() {
		t.Fatal("download badge shown for a local AZW3")
	}
	if card.hotCount.text.Text != "热1" || card.friendCount.text.Text != "友3" || card.mineCount.text.Text != "我2" {
		t.Fatalf("card counts = %q/%q/%q", card.hotCount.text.Text, card.friendCount.text.Text, card.mineCount.text.Text)
	}
	detail := u.detailBar.Text
	for _, want := range []string{"三体", "刘慈欣", "Kindle: 已转换", "未同步1"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("detail %q missing %q", detail, want)
		}
	}
	u.toggleTheme()
	if u.dark {
		t.Fatal("theme did not switch to light")
	}
}

func TestUIQueuedJobRemovedFromGrayButton(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.jobsMu.Lock()
	u.queued = append(u.queued, &job{book: b, target: "koreader", ctx: ctx, cancel: cancel})
	u.worker = true
	u.jobsMu.Unlock()
	if !u.toggleJob(b, "koreader") {
		t.Fatal("queued job was not removed")
	}
	if len(u.queued) != 0 {
		t.Fatalf("queued = %d", len(u.queued))
	}
}

func TestCardTitleIsTwoLinesMax(t *testing.T) {
	title := cardTitle("这是一个非常非常长的中文书名用来测试两行截断不会把图标挤出卡片")
	lines := strings.Split(title, "\n")
	if len(lines) > 2 {
		t.Fatalf("title has %d lines: %q", len(lines), title)
	}
	for _, line := range lines {
		if fyne.MeasureText(line, theme.TextSize(), fyne.TextStyle{}).Width > 122 {
			t.Fatalf("line too wide: %q", line)
		}
	}
}

func TestNotesCountUsesCloudWhenKindleEmpty(t *testing.T) {
	if got := notesCountText(&model.Book{WereadNotes: 3}); got != "云3" {
		t.Fatalf("notes count = %q", got)
	}
	if got := notesCountText(&model.Book{NotesCount: 2, WereadNotes: 3}); got != "笔2" {
		t.Fatalf("notes count = %q", got)
	}
}

func TestUnknownNoteCountsDoNotBecomeFalseUpdate(t *testing.T) {
	// A failed cache read leaves the remote counters at zero. Comparing
	// those zeros with a built local copy used to paint a red mismatch dot
	// and "有更新" on every downloaded book.
	b := &model.Book{
		BookID: "b1", Title: "三体", LocalAZW3: true,
		NoteCountsUnknown: true,
		LocalNotes:        4, LocalPublicNotes: 5,
	}
	if needsUpdate(b) {
		t.Fatal("unknown note counts produced an update badge")
	}
	if got := notesCountText(b); got != "笔记?" {
		t.Fatalf("notes count = %q, want 笔记?", got)
	}
	if got := syncStateText(b); got != "笔记?" {
		t.Fatalf("sync state = %q, want 笔记?", got)
	}
	if got := hotHoverText(b); !strings.Contains(got, "数量未知") {
		t.Fatalf("hot hover = %q, want unknown-count warning", got)
	}
	u := newTestUI(t)
	card := newBookCard(u, b)
	defer card.tip.manager.Hide()
	if card.hotCount.text.Text != "热 ?" ||
		card.friendCount.text.Text != "友 ?" ||
		card.mineCount.text.Text != "我 ?" {
		t.Fatalf("unknown count labels = %q/%q/%q",
			card.hotCount.text.Text, card.friendCount.text.Text, card.mineCount.text.Text)
	}
	if card.hotCount.dot.Visible() || card.friendCount.dot.Visible() || card.mineCount.dot.Visible() {
		t.Fatal("unknown counts painted a mismatch dot")
	}
}

func TestLoginChipShowsLoggingIn(t *testing.T) {
	u := newTestUI(t)
	u.loginActive = true
	u.updateLoginChip()
	if u.loginChip.AccessibilityLabel() != "微信读书 登录中" {
		t.Fatalf("login chip = %q", u.loginChip.AccessibilityLabel())
	}
	u.loginActive = false
	u.updateLoginChip()
	if u.loginChip.AccessibilityLabel() != "微信读书 未登录 · 点击登录" {
		t.Fatalf("login chip = %q", u.loginChip.AccessibilityLabel())
	}
}

func TestCardCloudCountWhenNoPendingUpload(t *testing.T) {
	if got := syncStateText(&model.Book{NotesCount: 2, WereadNotes: 3}); got != "云3" {
		t.Fatalf("sync state = %q", got)
	}
	if got := syncStateText(&model.Book{NotesCount: 2, WereadNotes: 3, NewNotes: []*model.Clipping{{Text: "x"}}}); got != "待1" {
		t.Fatalf("sync state = %q", got)
	}
}

func TestBookDetailOpensReadOnly(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	u.showBookDetail(b, detailOverview)
	// The test driver executes fyne.Do callbacks on the worker goroutine.
	// Drain the async cache load before inspecting any widget.
	u.detail.gen.Add(1)
	u.detail.wg.Wait()
	if u.detail == nil || !u.detail.visible || !u.detail.surface.Visible() {
		t.Fatal("detail page did not open")
	}
	if u.detail.title.Text != "三体" || u.detail.author.Text != "刘慈欣" {
		t.Fatalf("detail header = %q / %q", u.detail.title.Text, u.detail.author.Text)
	}
	u.detail.anns = []model.Annotation{{Key: "w:b1:1:1-2", Text: "划线", Note: "批注", ChapterTitle: "第一章", IsMine: true}}
	u.detail.public = []model.Annotation{{
		Key: "pub:b1:thought:r1", Text: "热门划线", Note: "书友想法",
		Author: "张三", Visibility: "public", SourceKind: "thought", Kind: "note",
	}}
	u.detail.renderMine()
	u.detail.renderPublic()
	u.detail.updateSegments()
	if len(u.detail.mineBox.Objects) == 0 || u.detail.segButtons[detailMine].btn.Text != "我的 1" {
		t.Fatalf("mine section objects=%d", len(u.detail.mineBox.Objects))
	}
	if len(u.detail.publicBox.Objects) == 0 || u.detail.segButtons[detailPublic].btn.Text != "书友 1" {
		t.Fatalf("public section objects=%d", len(u.detail.publicBox.Objects))
	}
	if detailHasForbiddenControl(u.detail.sheetBg) {
		t.Fatal("detail page contains an action or selection control")
	}
	u.hideBookDetail()
	if u.detail.visible || u.detail.surface.Visible() {
		t.Fatal("detail page did not close")
	}
}

func detailHasForbiddenControl(obj fyne.CanvasObject) bool {
	switch x := obj.(type) {
	case *fyne.Container:
		for _, child := range x.Objects {
			if detailHasForbiddenControl(child) {
				return true
			}
		}
	case *widget.Check, *widget.Entry, *widget.Select, *widget.RadioGroup:
		return true
	case *widget.Button:
		for _, bad := range []string{"导出", "拉到 Kindle", "上传", "同步", "删除", "推送", "已选"} {
			if strings.Contains(x.Text, bad) {
				return true
			}
		}
	}
	return false
}

func TestHasLocalUsesCatalogFlag(t *testing.T) {
	b := &model.Book{BookID: "b1", EPUBPath: "book.epub"}
	if hasLocal(b) {
		t.Fatal("intermediate EPUB counted as a local AZW3")
	}
	b.LocalAZW3 = true
	if !hasLocal(b) {
		t.Fatal("catalog local flag not recognized")
	}
	b.LocalAZW3 = false
	b.Staged = "missing.azw3"
	if hasLocal(b) {
		t.Fatal("missing staged AZW3 counted as local")
	}
}

func TestCardDoubleTapOpensDetail(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card missing")
	}
	card.tapWindowOverride = time.Second
	titleTap := &fyne.PointEvent{Position: fyne.NewPos(60, 200)}
	card.Tapped(titleTap)
	if u.detail.visible {
		t.Fatal("single tap on the title opened detail")
	}
	card.Tapped(titleTap)
	if !u.detail.visible || u.detail.book == nil || u.detail.book.BookID != "b1" {
		t.Fatal("double tap did not open detail")
	}
}

func TestSingleTapCoverOpensDetail(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	card.Tapped(&fyne.PointEvent{Position: fyne.NewPos(50, 60)})
	if !u.detail.visible || u.detail.book == nil || u.detail.book.BookID != "b1" {
		t.Fatal("single cover tap did not open detail")
	}
}

func TestNonCoverTapSelectsBook(t *testing.T) {
	u := newTestUI(t)
	b1 := &model.Book{BookID: "b1", Title: "三体"}
	b2 := &model.Book{BookID: "b2", Title: "三体 II"}
	u.catalog = []*model.Book{b1, b2}
	u.renderCatalog()
	u.selectBook(b1)
	second := u.cards[b2.BookID]
	second.Tapped(&fyne.PointEvent{Position: fyne.NewPos(60, 220)})
	if u.selected == nil || u.selected.BookID != b2.BookID {
		t.Fatalf("non-cover tap selected %#v", u.selected)
	}
	if second.bg.StrokeWidth != 3 {
		t.Fatalf("selected card border = %v, want 3", second.bg.StrokeWidth)
	}
	first := u.cards[b1.BookID]
	if first.bg.StrokeWidth != 1 {
		t.Fatalf("previously selected card border = %v, want 1", first.bg.StrokeWidth)
	}
	second.showHover()
	if second.bg.StrokeWidth != 3 || second.bg.Shadow.BlurRadius == 0 {
		t.Fatalf("hovered selected card = width %v shadow %v", second.bg.StrokeWidth, second.bg.Shadow.BlurRadius)
	}
	second.clearHover()
	if second.bg.StrokeWidth != 3 {
		t.Fatalf("selection ring lost after hover: %v", second.bg.StrokeWidth)
	}
}

func TestCancelBadgeIsNotDebounced(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体"}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	// Keep the worker from consuming the queue: this test checks badge
	// dispatch, and a racing worker would turn the tap into a cancel dialog.
	u.worker = true
	u.enqueue(b, "download-book", "下载")
	// Simulate the 400ms debounce left by the click that started the job.
	card.lastActionKind, card.lastAction = "download", time.Now()
	card.download.Tapped(&fyne.PointEvent{})
	if u.downloadPending("b1") {
		t.Fatal("cancel click was swallowed by the download debounce")
	}
}

func TestBadgeOpensDetailSection(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体"}
	card := newBookCard(u, b)
	card.mineCount.Tapped(&fyne.PointEvent{})
	if !u.detail.visible || u.detail.section != detailMine {
		t.Fatalf("mine badge section = %v", u.detail.section)
	}
	u.hideBookDetail()
	card.friendCount.Tapped(&fyne.PointEvent{})
	if !u.detail.visible || u.detail.section != detailPublic {
		t.Fatalf("friend badge section = %v", u.detail.section)
	}
}

func TestCoverGridFillsWidth(t *testing.T) {
	layout := &coverGridLayout{minWidth: cardMinWidth, height: cardMinHeight, gap: cardGridGap}
	objects := make([]fyne.CanvasObject, 6)
	for i := range objects {
		objects[i] = canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	}
	layout.Layout(objects, fyne.NewSize(1100, 500))
	last := objects[len(objects)-1]
	right := last.Position().X + last.Size().Width
	if right < 1099 || right > 1101 {
		t.Fatalf("grid right edge = %v, want 1100", right)
	}
}

func TestSyncBadgeSharesDownloadSlot(t *testing.T) {
	cover := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	dot := newDotButton(color.NRGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff}, nil)
	download := canvas.NewRectangle(color.Transparent)
	transport := canvas.NewRectangle(color.Transparent)
	box := newCoverBadgeBox(cover, dot, download, transport)
	r := box.CreateRenderer()
	r.Layout(fyne.NewSize(160, cardCoverHeight+dotHitSize/2))
	if dot.Position() != download.Position() || dot.Size() != download.Size() {
		t.Fatalf("sync badge = %v/%v, download = %v/%v", dot.Position(), dot.Size(), download.Position(), download.Size())
	}
	if dotVisualDim <= 10 {
		t.Fatalf("sync badge not visibly larger: %v", dotVisualDim)
	}
}

func TestSyncBadgeTracksLetterboxedImageCorner(t *testing.T) {
	for _, tc := range []struct {
		name string
		iw   int
		ih   int
	}{
		{"2x3", 100, 150},
		{"2x1", 200, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cover := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
			dot := newDotButton(color.NRGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff}, nil)
			download := canvas.NewRectangle(color.Transparent)
			transport := canvas.NewRectangle(color.Transparent)
			box := newCoverBadgeBox(cover, dot, download, transport)
			box.setCoverSize(tc.iw, tc.ih)
			box.CreateRenderer().Layout(fyne.NewSize(160, cardCoverHeight+dotHitSize/2))
			if dot.Position() != download.Position() || dot.Size() != download.Size() {
				t.Fatalf("sync badge = %v/%v, download = %v/%v", dot.Position(), dot.Size(), download.Position(), download.Size())
			}
		})
	}
}

func TestBookDetailShowsDownloadHintForUnbuiltBook(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	u.showBookDetail(b, detailOverview)
	u.detail.gen.Add(1) // stop the async cache load from replacing the book
	u.detail.wg.Wait()
	u.detail.renderOverview()
	if !u.detail.downloadHint.Visible() {
		t.Fatal("unbuilt book must show the download hint")
	}

	built := newTestUI(t)
	bb := &model.Book{BookID: "b2", Title: "三体 II", Author: "刘慈欣", CacheDir: t.TempDir()}
	built.showBookDetail(bb, detailOverview)
	built.detail.gen.Add(1)
	built.detail.wg.Wait()
	built.detail.renderOverview()
	if built.detail.downloadHint.Visible() {
		t.Fatal("built book must hide the download hint")
	}
}

func TestStatusIconsDecode(t *testing.T) {
	for _, kind := range []string{"weread", "kindle"} {
		res := statusIcon(kind, color.NRGBA{R: 0x07, G: 0xc1, B: 0x60, A: 0xff})
		if res == nil {
			t.Fatalf("nil %s icon", kind)
		}
		img, _, err := image.Decode(bytes.NewReader(res.Content()))
		if err != nil {
			t.Fatalf("%s icon is not a valid image: %v", kind, err)
		}
		if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
			t.Fatalf("%s icon size = %v, want 64x64", kind, b)
		}
	}
}

func TestPlanSyncFetchesNewPublicNotesOnce(t *testing.T) {
	remoteOnly := &model.Book{BookID: "b0", Title: "未下载", InWeRead: true}
	if _, ok := planSync(remoteOnly); ok {
		t.Fatal("undownloaded shelf book must not enter the sync plan")
	}
	b := &model.Book{BookID: "b1", Title: "三体", InWeRead: true, CacheDir: t.TempDir(), LocalAZW3: true}
	if _, ok := planSync(b); ok {
		t.Fatal("a downloaded but unchanged book must not enter the refresh list")
	}
	cachedOnly := &model.Book{BookID: "b2", Title: "只有缓存", InWeRead: true, CacheDir: t.TempDir(), EPUBPath: "/tmp/x.epub"}
	if _, ok := planSync(cachedOnly); ok {
		t.Fatal("an EPUB cache without an AZW3 must not enter the sync plan")
	}
	b.Stale = true
	if p, ok := planSync(b); !ok || p.direction != syncDownload {
		t.Fatalf("stale downloaded book plan = %#v ok=%v", p, ok)
	}
}

func TestChipStateUsesShapeAndTint(t *testing.T) {
	c := newChip("kindle", "Kindle 已连接", color.NRGBA{R: 0x4a, G: 0xde, B: 0x80, A: 0xff}, nil)
	for state, want := range map[chipState]string{chipOn: "✓", chipBusy: "…", chipError: "!", chipOff: "–"} {
		c.SetStatus("状态", color.NRGBA{R: 0x94, G: 0xa3, B: 0xb8, A: 0xff}, state)
		if c.badge.Text != want {
			t.Fatalf("state %d badge = %q, want %q", state, c.badge.Text, want)
		}
	}
}

func TestConnectSoundOnlyOnRisingEdge(t *testing.T) {
	u := newTestUI(t)
	u.noteConnection("device", true) // baseline at startup
	if !u.lastConnectChime.IsZero() {
		t.Fatal("startup connected state must not chime")
	}
	u.noteConnection("device", false)
	u.noteConnection("device", true)
	if u.lastConnectChime.IsZero() {
		t.Fatal("disconnect→connect did not schedule a chime")
	}
}

func TestDeletedCardTurnsGray(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/test/Kindle/documents/三体.azw3", LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card missing")
	}
	u.applyKindleDeleted(b)
	if b.LocalAZW3 || b.Shelf != "" {
		t.Fatalf("deleted book state = %#v", b)
	}
	if card.cover.Translucency == 0 {
		t.Fatal("deleted card cover was not dimmed")
	}
	if !card.download.Visible() {
		t.Fatal("deleted card did not offer download")
	}
}

func TestPaintDeletePendingIsImmediate(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/test/Kindle/documents/三体.azw3", LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	u.paintDeletePending(b)
	if card.book.LocalAZW3 || !card.download.Visible() {
		t.Fatalf("pending delete not painted: %#v download=%v", card.book, card.download.Visible())
	}
}

func TestDeleteNowRepaintsCardAsNotDownloaded(t *testing.T) {
	u := newTestUI(t)
	docs := filepath.Join(u.svc.RootPath(), "documents")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	shelf := filepath.Join(docs, "三体.azw3")
	if err := os.WriteFile(shelf, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: shelf, LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.deleteNow(b)
	u.deleteWG.Wait()
	if _, err := os.Stat(shelf); !os.IsNotExist(err) {
		t.Fatalf("shelf file still exists: %v", err)
	}
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card disappeared")
	}
	if card.book.LocalAZW3 || card.book.Shelf != "" {
		t.Fatalf("book state = %#v", card.book)
	}
	if card.cover.Translucency == 0 {
		t.Fatalf("cover not repainted as not downloaded: trans=%v", card.cover.Translucency)
	}
	if !card.download.Visible() {
		t.Fatal("deleted card did not offer download")
	}
}

func TestApplyBookRefreshedHidesSyncBadgeImmediately(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", LocalAZW3: true, PublicNotes: 5, LocalPublicNotes: 0}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	card := u.cards[b.BookID]
	card.applyCoverState()
	if !card.dot.Visible() {
		t.Fatal("sync badge not visible before refresh")
	}
	u.jobsMu.Lock()
	u.queued = append(u.queued, &job{book: b, target: "sync-full"})
	u.jobsMu.Unlock()
	card.applyCoverState()
	if !card.dot.busy {
		t.Fatal("sync badge did not enter busy state")
	}
	u.jobsMu.Lock()
	u.queued = nil
	u.jobsMu.Unlock()
	u.applyBookRefreshed(&model.Book{BookID: "b1", PublicNotes: 5, WereadNotes: 3})
	if card.dot.Visible() {
		t.Fatal("sync badge still visible after successful sync")
	}
	if needsUpdate(card.book) {
		t.Fatalf("book still needs update: %#v", card.book)
	}
	if u.syncPending(b.BookID) {
		t.Fatal("busy state was not cleared")
	}
}

func TestCatalogKeyboardSelection(t *testing.T) {
	u := newTestUI(t)
	var books []*model.Book
	for i := 0; i < 6; i++ {
		books = append(books, &model.Book{BookID: fmt.Sprintf("b%d", i), Title: fmt.Sprintf("书%d", i)})
	}
	u.catalog = books
	u.renderCatalog()
	u.gridLayout.width = 500
	u.selectBook(books[0])
	if !u.handleCatalogKey(&fyne.KeyEvent{Name: fyne.KeyRight}) || u.selected.BookID != "b1" {
		t.Fatalf("right selected %#v", u.selected)
	}
	if !u.handleCatalogKey(&fyne.KeyEvent{Name: fyne.KeyDown}) {
		t.Fatal("down not handled")
	}
	if u.selected.BookID != "b4" {
		t.Fatalf("down selected %s, want b4", u.selected.BookID)
	}
	if !u.handleCatalogKey(&fyne.KeyEvent{Name: fyne.KeyHome}) || u.selected.BookID != "b0" {
		t.Fatalf("home selected %#v", u.selected)
	}
	if !u.handleCatalogKey(&fyne.KeyEvent{Name: fyne.KeyEnd}) || u.selected.BookID != "b5" {
		t.Fatalf("end selected %#v", u.selected)
	}
}

func TestSyncBatchSummaryText(t *testing.T) {
	title, msg := syncBatchSummaryText(3, 0, 0, 12, 4, 0, 0)
	if title != "笔记同步完成" || !strings.Contains(msg, "成功 3 本") || !strings.Contains(msg, "上传成功 12 条") {
		t.Fatalf("all-success summary = %q / %q", title, msg)
	}
	title, msg = syncBatchSummaryText(1, 1, 1, 2, 0, 3, 1)
	if title != "笔记同步部分完成" || !strings.Contains(msg, "失败 1 本") ||
		!strings.Contains(msg, "未执行 1 本") || !strings.Contains(msg, "书友内容失败 1 本") {
		t.Fatalf("partial summary = %q / %q", title, msg)
	}
}

func TestSyncBatchSummaryAccumulatesOnce(t *testing.T) {
	u := &ui{}
	u.batchMu.Lock()
	u.batchSummary = true
	u.batchInitial = 2
	u.batchIDs = map[string]bool{"b1": true, "b2": true}
	u.batchMu.Unlock()
	u.batchRecordSyncResult("b1", service.SyncBookResult{Uploaded: 2, Skipped: 1})
	u.batchRecordSyncFailure("b2")
	title, msg, ok := u.takeSyncBatchSummary()
	if !ok || title != "笔记同步部分完成" || !strings.Contains(msg, "成功 1 本，失败 1 本") {
		t.Fatalf("summary = %q / %q ok=%v", title, msg, ok)
	}
	if _, _, ok := u.takeSyncBatchSummary(); ok {
		t.Fatal("summary was emitted twice")
	}
}

func TestLocalizeLoginError(t *testing.T) {
	cases := map[string]string{
		"QR expired — rerun login":                  "二维码已过期",
		"QR login declined in WeChat — rerun login": "已在微信中取消登录",
		"network unreachable":                       "network unreachable",
		"登录态加载失败":                                   "登录态加载失败",
	}
	for in, want := range cases {
		if got := localizeLoginError(in); got != want {
			t.Fatalf("localizeLoginError(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApplyBookSyncResultKeepsWarningOnUploadFailure(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", LocalAZW3: true, Stale: true, NotesOutOfSync: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.applyBookSyncResult(&model.Book{BookID: "b1"}, service.SyncBookResult{Failed: 2})
	card := u.cards[b.BookID]
	if u.syncWarn[b.BookID] == "" {
		t.Fatal("upload failure warning was not recorded")
	}
	if !card.dot.Visible() || !card.dot.warn {
		t.Fatalf("warning badge not visible: visible=%v warn=%v", card.dot.Visible(), card.dot.warn)
	}
	if b.Stale {
		t.Fatal("successful rebuild should clear Stale even when two uploads failed")
	}
}

func TestApplyBookSyncResultKeepsWarningOnPublicFailure(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{
		BookID: "b1", Title: "三体", LocalAZW3: true,
		WereadNotes: 0, LocalNotes: 0, PublicNotes: 5, LocalPublicNotes: 0,
		Stale: true, NotesOutOfSync: true, Status: "有更新",
	}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.applyBookSyncResult(&model.Book{BookID: "b1", WereadNotes: 3, PublicNotes: 0},
		service.SyncBookResult{PublicErr: "书友接口失败"})
	card := u.cards[b.BookID]
	if u.syncPending(b.BookID) {
		t.Fatal("busy state was not cleared after partial sync")
	}
	if u.syncWarn[b.BookID] == "" {
		t.Fatal("public failure warning was not recorded")
	}
	if !card.dot.Visible() || !card.dot.warn {
		t.Fatalf("warning badge not visible: visible=%v warn=%v", card.dot.Visible(), card.dot.warn)
	}
	if b.LocalNotes != 3 {
		t.Fatalf("local private-note count = %d, want 3", b.LocalNotes)
	}
}

func TestApplyCatalogKeepsDeletedBookUndownloaded(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/test/Kindle/documents/三体.azw3", LocalAZW3: true}
	u.deletedIDs[b.BookID] = true
	u.applyCatalog([]*model.Book{b})
	if b.LocalAZW3 {
		t.Fatalf("stale catalog resurrected deleted book: %#v", b)
	}
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card missing after catalog apply")
	}
	if card.book.LocalAZW3 || !card.download.Visible() {
		t.Fatalf("card not in not-downloaded mode: %#v", card.book)
	}
}

func TestJobProgressDropsCancelledCallbacks(t *testing.T) {
	u := newTestUI(t)
	// Keep the asynchronous pump out of this state-machine test.
	u.progressOnce.Do(func() {})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &job{book: &model.Book{BookID: "b1", Title: "三体"}, target: "kindle", ctx: ctx}
	u.jobsMu.Lock()
	u.active = j
	u.jobsMu.Unlock()
	progress := u.jobProgress(j)
	progress(1, 10, "第一章")
	u.progressMu.Lock()
	got := u.progressDone
	u.progressMu.Unlock()
	if got != 1 {
		t.Fatalf("active progress = %d, want 1", got)
	}
	cancel()
	progress(2, 10, "过期章节")
	u.progressMu.Lock()
	got = u.progressDone
	u.progressMu.Unlock()
	if got != 1 {
		t.Fatalf("cancelled job updated progress to %d", got)
	}
}

func TestRemoveQueuedSyncClearsBusyBadge(t *testing.T) {
	u := newTestUI(t)
	u.worker = true
	b := &model.Book{BookID: "b1", Title: "三体", LocalAZW3: true, Stale: true}
	u.enqueue(b, "sync-full", "排队")
	u.jobsMu.Lock()
	j := u.queued[0]
	u.jobsMu.Unlock()
	if !u.syncPending(b.BookID) {
		t.Fatal("queued sync was not busy")
	}
	if !u.removeQueuedJob(j) {
		t.Fatal("queued job was not removable")
	}
	if u.syncPending(b.BookID) {
		t.Fatal("removed queued sync left the busy badge stuck")
	}
}

func TestCancelDeletePendingRestoresKnownFile(t *testing.T) {
	u := newTestUI(t)
	shelf := filepath.Join(u.svc.RootPath(), "documents", "三体.azw3")
	if err := os.WriteFile(shelf, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: shelf, LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.deletedIDs[b.BookID] = true
	u.deleting[b.BookID] = true
	u.paintDeletePending(b)
	u.cancelDeletePending(b.BookID)
	if u.deletedIDs[b.BookID] || u.deleting[b.BookID] {
		t.Fatal("delete overlay was not cleared")
	}
	if !b.LocalAZW3 || b.Status != "已入书架" {
		t.Fatalf("book was not restored: %#v", b)
	}
	card := u.cards[b.BookID]
	if card == nil || card.book.LocalAZW3 != true || card.download.Visible() {
		t.Fatalf("card not restored: %#v", card)
	}
}

func TestEnqueueFrontMovesSingleBookAheadOfBatch(t *testing.T) {
	u := newTestUI(t)
	// Prevent the worker from consuming the queue; this test only checks order.
	u.worker = true
	b1 := &model.Book{BookID: "b1", Title: "第一本", LocalAZW3: true, Stale: true}
	b2 := &model.Book{BookID: "b2", Title: "第二本", LocalAZW3: true, Stale: true}
	u.enqueue(b1, "sync-full", "排队")
	u.enqueue(b2, "sync-full", "排队")
	u.enqueueFront(b2, "sync-full", "优先")
	u.jobsMu.Lock()
	queued := append([]*job(nil), u.queued...)
	u.jobsMu.Unlock()
	if len(queued) != 3 {
		t.Fatalf("queue length = %d, want 3", len(queued))
	}
	if queued[0].book.BookID != "b2" {
		t.Fatalf("front job = %s, want b2", queued[0].book.BookID)
	}
	if !u.syncPending("b1") || !u.syncPending("b2") {
		t.Fatal("queued sync was not derived as busy")
	}
}

func TestIndeterminateSurvivesStaleProgressFrame(t *testing.T) {
	u := newTestUI(t)
	u.progressOnce.Do(func() {})
	u.indeterminate("正在同步笔记与文件")
	if !u.progressInf.Visible() {
		t.Fatal("indeterminate bar not visible")
	}
	u.renderProgress(5, 10, "chapter", "prev book", 0, false, 0, 0, "", false, 0, "")
	if !u.progressInf.Visible() {
		t.Fatal("stale progress frame hid the indeterminate bar")
	}
}

func TestPhaseProgressKeepsDeterminatePercentage(t *testing.T) {
	u := newTestUI(t)
	u.progressOnce.Do(func() {}) // render synchronously in this test
	u.progressMu.Lock()
	u.progressWant = true
	u.progressMu.Unlock()
	u.renderProgress(0, 1, "", "三体", 0, false, 0, 0, "", true, 0.6, "正在转换为 AZW3…")
	if !u.progress.Visible() {
		t.Fatal("phase progress did not show the determinate bar")
	}
	if got := u.progress.Value; got != 0.6 {
		t.Fatalf("phase progress value = %v, want 0.6", got)
	}
	if want := "《三体》正在转换为 AZW3…"; !strings.Contains(u.status.Text, want) {
		t.Fatalf("status = %q, want %q", u.status.Text, want)
	}
}

func TestFinishBookStatusStagedOnly(t *testing.T) {
	u := newTestUI(t)
	staged := filepath.Join(t.TempDir(), "book.azw3")
	if err := os.WriteFile(staged, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "书", LocalAZW3: true, Staged: staged}
	u.finishBookStatus(b)
	if b.Status != "已转换待复制" {
		t.Fatalf("staged-only status = %q, want 已转换待复制", b.Status)
	}
}

func TestSyncBatchProgressTracksCompletion(t *testing.T) {
	u := newTestUI(t)
	b1 := &model.Book{BookID: "b1", Title: "一"}
	b2 := &model.Book{BookID: "b2", Title: "二"}
	u.startSyncBatch([]syncPlan{{book: b1}, {book: b2}})
	if done, total, ok := u.batchStartJob(b1); !ok || done != 0 || total != 2 {
		t.Fatalf("start = %d/%d ok=%v", done, total, ok)
	}
	if done, total, ok := u.batchFinishJob("b1"); !ok || done != 1 || total != 2 {
		t.Fatalf("finish = %d/%d ok=%v", done, total, ok)
	}
	if done, total, ok := u.batchFinishJob("b2"); !ok || done != 2 || total != 2 {
		t.Fatalf("finish2 = %d/%d ok=%v", done, total, ok)
	}
	if active, _, _, _ := u.batchSnapshot(); active {
		t.Fatal("batch still active after all jobs")
	}
}

func TestDetailActionsFollowBookState(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", PublicNotes: 3, WereadNotes: 2}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	p := u.detail
	p.book = b
	p.updateChips()
	if !p.downloadBtn.Visible() || p.deleteBtn.Visible() || p.syncBtn.Visible() {
		t.Fatalf("not downloaded: download=%v delete=%v sync=%v",
			p.downloadBtn.Visible(), p.deleteBtn.Visible(), p.syncBtn.Visible())
	}
	b.LocalAZW3 = true
	b.Shelf = filepath.Join(u.svc.RootPath(), "documents", "三体.azw3")
	b.LocalPublicNotes, b.LocalNotes = 1, 1
	p.updateChips()
	if p.downloadBtn.Visible() || !p.deleteBtn.Visible() || !p.syncBtn.Visible() {
		t.Fatalf("downloaded stale: download=%v delete=%v sync=%v",
			p.downloadBtn.Visible(), p.deleteBtn.Visible(), p.syncBtn.Visible())
	}
	b.LocalPublicNotes, b.LocalNotes = b.PublicNotes, b.WereadNotes
	p.updateChips()
	if p.downloadBtn.Visible() || !p.deleteBtn.Visible() || p.syncBtn.Visible() {
		t.Fatalf("downloaded current: download=%v delete=%v sync=%v",
			p.downloadBtn.Visible(), p.deleteBtn.Visible(), p.syncBtn.Visible())
	}
	u.hideBookDetail()
}

func TestToggleThemeRepaintsCanvas(t *testing.T) {
	u := newTestUI(t)
	u.app.Settings().SetTheme(newInkTheme(theme.VariantDark))
	u.dark = true
	u.applyTheme()
	u.win.Resize(fyne.NewSize(900, 700))
	dark := u.win.Canvas().Capture()
	u.toggleTheme()
	if u.dark {
		t.Fatal("toggle did not switch to light")
	}
	light := u.win.Canvas().Capture()
	if dark == nil || light == nil {
		t.Fatal("canvas capture failed")
	}
	p := image.Pt(8, 8)
	dr, dg, db, _ := dark.At(p.X, p.Y).RGBA()
	lr, lg, lb, _ := light.At(p.X, p.Y).RGBA()
	if dr == lr && dg == lg && db == lb {
		t.Fatal("background did not repaint after theme toggle")
	}
}

func TestLoadMoreAppendsInsteadOfRebuilding(t *testing.T) {
	u := newTestUI(t)
	p := u.detail
	p.book = &model.Book{BookID: "b1", Title: "三体"}
	p.cacheLoaded = true
	for i := 0; i < 100; i++ {
		p.public = append(p.public, model.Annotation{Key: fmt.Sprintf("k%d", i), Text: "内容", Kind: "bestbookmark"})
		p.anns = append(p.anns, model.Annotation{Key: fmt.Sprintf("m%d", i), Text: "内容"})
	}
	p.publicLimit, p.mineLimit = detailPageSize, detailPageSize
	p.renderPublic()
	p.renderMine()
	firstGroup := p.publicGroups[0].box.Objects
	if p.publicShown != detailPageSize || p.mineShown != detailPageSize {
		t.Fatalf("initial shown = %d/%d", p.publicShown, p.mineShown)
	}
	p.appendPublicPage(2 * detailPageSize)
	p.appendMinePage(detailPageSize, 2*detailPageSize)
	if p.publicShown != 2*detailPageSize || p.mineShown != 2*detailPageSize {
		t.Fatalf("appended shown = %d/%d", p.publicShown, p.mineShown)
	}
	if len(firstGroup) == 0 || len(p.publicGroups[0].box.Objects) <= len(firstGroup) {
		t.Fatal("public page did not append to the existing group")
	}
	if len(p.public) != 100 || len(p.anns) != 100 {
		t.Fatal("paging changed the underlying note slices")
	}
}

func TestVirtualGridHidesFarRows(t *testing.T) {
	u := newTestUI(t)
	for i := 0; i < 120; i++ {
		u.catalog = append(u.catalog, &model.Book{BookID: fmt.Sprintf("b%03d", i), Title: fmt.Sprintf("书%d", i)})
	}
	u.gridLayout.width = 1000
	u.gridLayout.height = 190
	u.gridLayout.gap = 12
	u.catalogScroll.Resize(fyne.NewSize(1000, 600))
	u.renderCatalog()
	created := 0
	for _, obj := range u.grid.Objects {
		if _, ok := obj.(*bookCard); ok {
			created++
		}
	}
	if created == 0 || created >= len(u.grid.Objects) {
		t.Fatalf("virtual grid created %d/%d cards", created, len(u.grid.Objects))
	}
	u.catalogScroll.Offset = fyne.NewPos(0, 4000)
	u.applyGridWindow()
	if _, ok := u.grid.Objects[len(u.grid.Objects)-1].(*bookCard); !ok {
		t.Fatal("scrolling to the end did not materialize the last row")
	}
	if len(u.allCards) >= len(u.catalog) {
		t.Fatalf("card pool grew to %d for %d books", len(u.allCards), len(u.catalog))
	}
}

func TestDetailShowsCancelWhileBookJobRuns(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	p := u.detail
	p.book = b
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.jobsMu.Lock()
	u.queued = append(u.queued, &job{book: b, target: "sync-full", ctx: ctx, cancel: cancel})
	u.jobsMu.Unlock()
	p.updateChips()
	if !p.cancelBtn.Visible() || p.deleteBtn.Visible() || p.syncBtn.Visible() || p.downloadBtn.Visible() {
		t.Fatalf("busy row: cancel=%v delete=%v sync=%v download=%v",
			p.cancelBtn.Visible(), p.deleteBtn.Visible(), p.syncBtn.Visible(), p.downloadBtn.Visible())
	}
	u.jobsMu.Lock()
	u.queued = nil
	u.jobsMu.Unlock()
	p.updateChips()
	if p.cancelBtn.Visible() || !p.deleteBtn.Visible() {
		t.Fatalf("idle row: cancel=%v delete=%v", p.cancelBtn.Visible(), p.deleteBtn.Visible())
	}
}

func TestDownloadBadgeShowsBusyAndRejectsDuplicate(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体"}
	card := newBookCard(u, b)
	card.applyCoverState()
	if !card.download.Visible() || card.download.glyph.Text != "↓" {
		t.Fatalf("idle download badge = visible:%v glyph:%q", card.download.Visible(), card.download.glyph.Text)
	}

	u.active = &job{book: b, target: "download-book"}
	card.applyCoverState()
	if !card.download.Visible() || card.download.glyph.Text != "×" {
		t.Fatalf("busy download badge = visible:%v glyph:%q", card.download.Visible(), card.download.glyph.Text)
	}
	if !u.downloadPending("b1") {
		t.Fatal("downloadPending missed the active download")
	}
	// A queued/active download owns the corner slot even if a local copy is
	// already present; the user still needs the red cancel glyph.
	b.LocalAZW3 = true
	card.applyCoverState()
	if !card.download.Visible() || card.download.glyph.Text != "×" {
		t.Fatalf("active download hidden by local copy: visible:%v glyph:%q", card.download.Visible(), card.download.glyph.Text)
	}
	b.LocalAZW3 = false

	before := len(u.queued)
	u.downloadBook(b)
	if len(u.queued) != before {
		t.Fatalf("duplicate download enqueued: %d -> %d", before, len(u.queued))
	}
	u.toggleKindle(b)
	if len(u.queued) != before {
		t.Fatalf("download icon enqueued a second job: %d -> %d", before, len(u.queued))
	}
	u.active = nil
	card.applyCoverState()
	if card.download.glyph.Text != "↓" {
		t.Fatalf("busy glyph did not reset: %q", card.download.glyph.Text)
	}
}

func TestCloudStatusChipIcon(t *testing.T) {
	res := statusIcon("cloud", color.NRGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff})
	if res == nil {
		t.Fatal("cloud status icon is nil")
	}
	img, err := png.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
		t.Fatalf("cloud icon = %v, want 32x32 padded", img.Bounds())
	}
}

func TestAmazonAuthRedirectDetection(t *testing.T) {
	good := "https://www.amazon.com/gp/sendtokindle?openid.assoc_handle=x&authorization_code=abc"
	if !isAmazonAuthRedirect(good) {
		t.Fatal("valid Amazon redirect not detected")
	}
	for _, bad := range []string{
		"",
		"https://www.amazon.com/gp/sendtokindle",
		"https://example.com/?authorization_code=abc",
	} {
		if isAmazonAuthRedirect(bad) {
			t.Fatalf("false positive: %q", bad)
		}
	}
}

func TestTransportBadgeShowsCloudOrUSB(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: "/media/test/Kindle/documents/测试.azw3", LocalAZW3: true, Transport: model.TransportUSB}
	card := newBookCard(u, b)
	card.applyCoverState()
	if !card.transport.Visible() || card.transport.kind != "usb" {
		t.Fatalf("USB transport badge = visible:%v kind:%q", card.transport.Visible(), card.transport.kind)
	}
	if card.download.Visible() {
		t.Fatal("download action still visible for a USB book")
	}

	b.Transport = model.TransportCloud
	b.CloudState = model.DeliveryDownloaded
	card.applyCoverState()
	if !card.transport.Visible() || card.transport.kind != "cloud" {
		t.Fatalf("cloud transport badge = visible:%v kind:%q", card.transport.Visible(), card.transport.kind)
	}

	b.Shelf, b.LocalAZW3, b.CloudState = "", false, model.DeliverySent
	card.applyCoverState()
	if !card.transport.Visible() || card.transport.kind != "cloud" {
		t.Fatal("pending cloud delivery lost its cloud badge")
	}
	if !card.download.Visible() {
		t.Fatal("incomplete cloud download must expose the overwrite/download action")
	}
}

func TestTransportIcons(t *testing.T) {
	for _, kind := range []string{"cloud", "usb"} {
		res := transportIcon(kind, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
		if res == nil {
			t.Fatalf("%s transport icon is nil", kind)
		}
		img, err := png.Decode(bytes.NewReader(res.Content()))
		if err != nil || img.Bounds().Dx() != 32 {
			t.Fatalf("%s transport icon = %v err=%v", kind, img.Bounds(), err)
		}
	}
}

func TestCloudDownloadedNeedsConversion(t *testing.T) {
	b := &model.Book{Transport: model.TransportCloud, CloudState: model.DeliveryDownloaded, LocalAZW3: true}
	if !needsUpdate(b) {
		t.Fatal("cloud-downloaded book must show the sync dot")
	}
	u := newTestUI(t)
	u.selected = b
	u.finishBookStatus(b)
	if b.Status != "云端待转换" {
		t.Fatalf("status = %q, want 云端待转换", b.Status)
	}
	b.Transport = model.TransportUSB
	if needsUpdate(b) {
		t.Fatal("converted book keeps the cloud sync dot")
	}
}

func TestCanceledDownloadRestoresNotDownloaded(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "测试", LocalAZW3: true, EPUBPath: filepath.Join(t.TempDir(), "cached.epub")}
	u.catalog = []*model.Book{b}
	u.resetCanceledDownloadUI("b1")
	if b.LocalAZW3 || b.Status != "未下载" {
		t.Fatalf("canceled download = local:%v status:%q", b.LocalAZW3, b.Status)
	}
}

func TestDetailSurfaceOpensFromLeft(t *testing.T) {
	s := &detailSurface{
		scrim:  newDetailScrim(nil),
		sheet:  &detailSheet{},
		left:   true,
		width:  500,
		offset: 0,
	}
	r := s.CreateRenderer()
	r.Layout(fyne.NewSize(1180, 800))
	if x := s.sheet.Position().X; x != 0 {
		t.Fatalf("left-open sheet x = %v, want 0", x)
	}
	s.offset = 500
	r.Layout(fyne.NewSize(1180, 800))
	if x := s.sheet.Position().X; x != -500 {
		t.Fatalf("left-closed sheet x = %v, want -500", x)
	}
}

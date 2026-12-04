package gui

import (
	"bytes"
	"context"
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
			OnKOReader: true, InWeRead: true, NotesCount: 1,
			WereadNotes: 2, PublicNotes: 3, LocalNotes: 2, LocalPublicNotes: 1,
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
	if card.friendCount.text.Text != "友3" || card.mineCount.text.Text != "我2" {
		t.Fatalf("card counts = %q/%q", card.friendCount.text.Text, card.mineCount.text.Text)
	}
	detail := u.detailBar.Text
	for _, want := range []string{"三体", "刘慈欣", "Kindle: 已转换", "未同步1"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("detail %q missing %q", detail, want)
		}
	}
	if !card.selected {
		t.Fatal("selected card not highlighted")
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

func TestLoginChipShowsLoggingIn(t *testing.T) {
	u := newTestUI(t)
	u.loginActive = true
	u.updateLoginChip()
	if u.loginChip.AccessibilityLabel() != "微信读书 登录中" {
		t.Fatalf("login chip = %q", u.loginChip.AccessibilityLabel())
	}
	u.loginActive = false
	u.updateLoginChip()
	if u.loginChip.AccessibilityLabel() != "微信读书 未登录" {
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

func TestArrowKeysMoveBetweenCards(t *testing.T) {
	u := newTestUI(t)
	b1 := &model.Book{BookID: "b1", Title: "三体"}
	b2 := &model.Book{BookID: "b2", Title: "三体 II"}
	u.catalog = []*model.Book{b1, b2}
	u.renderCatalog()
	u.grid.Resize(fyne.NewSize(600, 400))
	first := u.cards[b1.BookID]
	first.TypedKey(&fyne.KeyEvent{Name: fyne.KeyRight})
	if u.selected == nil || u.selected.BookID != b2.BookID {
		t.Fatalf("selected after right = %#v", u.selected)
	}
	second := u.cards[b2.BookID]
	second.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft})
	if u.selected == nil || u.selected.BookID != b1.BookID {
		t.Fatalf("selected after left = %#v", u.selected)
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
	layout := &coverGridLayout{minWidth: 148, height: 264, gap: 8}
	objects := make([]fyne.CanvasObject, 7)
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
	remove := canvas.NewRectangle(color.Transparent)
	box := newCoverBadgeBox(cover, dot, download, remove)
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
			box := newCoverBadgeBox(cover, dot, download, canvas.NewRectangle(color.Transparent))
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
		img, err := png.Decode(bytes.NewReader(res.Content()))
		if err != nil {
			t.Fatalf("%s icon: %v", kind, err)
		}
		if img.Bounds().Dx() != 24 || img.Bounds().Dy() != 24 {
			t.Fatalf("%s icon bounds = %v", kind, img.Bounds())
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

func TestDeletedCardStopsJiggleAndTurnsGray(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/pi/Kindle/documents/三体.azw3", LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.editMode = true
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card missing")
	}
	card.setEditMode(true)
	card.setJiggle(1.2)
	u.applyKindleDeleted(b)
	if card.editMode {
		t.Fatal("deleted card still in edit mode")
	}
	if card.coverBox.jiggle != 0 {
		t.Fatalf("deleted card still jiggles: %v", card.coverBox.jiggle)
	}
	if b.LocalAZW3 || b.Shelf != "" {
		t.Fatalf("deleted book state = %#v", b)
	}
	if card.cover.Translucency == 0 {
		t.Fatal("deleted card cover was not dimmed")
	}
	if !card.download.Visible() {
		t.Fatal("deleted card did not show the download badge")
	}
}

func TestPaintDeletePendingIsImmediate(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/pi/Kindle/documents/三体.azw3", LocalAZW3: true}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.editMode = true
	card := u.cards[b.BookID]
	card.setEditMode(true)
	u.paintDeletePending(b)
	if card.book.LocalAZW3 || !card.download.Visible() {
		t.Fatalf("pending delete not painted: %#v", card.book)
	}
	if card.editMode || card.coverBox.jiggle != 0 {
		t.Fatal("pending delete did not stop edit mode/jiggle")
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
	u.editMode = true
	u.cards[b.BookID].setEditMode(true)
	u.deleteNow(b)
	u.deleteWG.Wait()
	if _, err := os.Stat(shelf); !os.IsNotExist(err) {
		t.Fatalf("shelf file still exists: %v", err)
	}
	card := u.cards[b.BookID]
	if card == nil {
		t.Fatal("card disappeared")
	}
	if card.editMode || card.coverBox.jiggle != 0 {
		t.Fatalf("card still editing: edit=%v jiggle=%v", card.editMode, card.coverBox.jiggle)
	}
	if card.book.LocalAZW3 || card.book.Shelf != "" {
		t.Fatalf("book state = %#v", card.book)
	}
	if card.cover.Translucency == 0 || !card.download.Visible() {
		t.Fatalf("cover not repainted as not downloaded: trans=%v download=%v", card.cover.Translucency, card.download.Visible())
	}
}

func TestApplyBookRefreshedHidesSyncBadgeImmediately(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", LocalAZW3: true, PublicNotes: 5, LocalPublicNotes: 0}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.editMode = false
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

func TestApplyBookSyncResultKeepsWarningOnPublicFailure(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{
		BookID: "b1", Title: "三体", LocalAZW3: true,
		WereadNotes: 0, LocalNotes: 0, PublicNotes: 5, LocalPublicNotes: 0,
		Stale: true, NotesOutOfSync: true, Status: "有更新",
	}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	u.applyBookSyncResult(&model.Book{BookID: "b1", WereadNotes: 3, PublicNotes: 0}, "书友接口失败")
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
	b := &model.Book{BookID: "b1", Title: "三体", Shelf: "/media/pi/Kindle/documents/三体.azw3", LocalAZW3: true}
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
	u.renderProgress(5, 10, "chapter", "prev book", 0, false, 0, 0, "")
	if !u.progressInf.Visible() {
		t.Fatal("stale progress frame hid the indeterminate bar")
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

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
	if u.detail == nil || !u.detail.visible || !u.detail.surface.Visible() {
		t.Fatal("detail page did not open")
	}
	if u.detail.title.Text != "三体" || u.detail.author.Text != "刘慈欣" {
		t.Fatalf("detail header = %q / %q", u.detail.title.Text, u.detail.author.Text)
	}
	u.detail.gen.Add(1) // invalidate the async cache load from showBookDetail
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
	card.Tapped(&fyne.PointEvent{})
	if u.detail.visible {
		t.Fatal("single tap opened detail")
	}
	card.Tapped(&fyne.PointEvent{})
	if !u.detail.visible || u.detail.book == nil || u.detail.book.BookID != "b1" {
		t.Fatal("double tap did not open detail")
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

func TestCoverDotCenterPinnedToCoverCorner(t *testing.T) {
	cover := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	dot := newDotButton(color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}, nil)
	download := canvas.NewRectangle(color.Transparent)
	remove := canvas.NewRectangle(color.Transparent)
	box := newCoverBadgeBox(cover, dot, download, remove)
	r := box.CreateRenderer()
	r.Layout(fyne.NewSize(160, cardCoverHeight+dotHitSize/2))
	wantX := cover.Position().X + cover.Size().Width
	wantY := cover.Position().Y
	gotX := dot.Position().X + dot.Size().Width/2
	gotY := dot.Position().Y + dot.Size().Height/2
	if gotX != wantX || gotY != wantY {
		t.Fatalf("dot center = (%v,%v), cover corner = (%v,%v)", gotX, gotY, wantX, wantY)
	}
	if dotVisualDim <= 10 {
		t.Fatalf("update dot not visibly larger: %v", dotVisualDim)
	}
}

func TestCoverDotTracksLetterboxedImageCorner(t *testing.T) {
	cases := []struct {
		name  string
		iw    int
		ih    int
		wantX float32
		wantY float32
	}{
		// 2:3 portrait: width-limited, 6px side gutters in the 112x150 box.
		{"2x3", 100, 150, 130, 14},
		// Wide image: height-limited, displayed image is 112x56, 47px top/bottom.
		{"2x1", 200, 100, 136, 61},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cover := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
			dot := newDotButton(color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}, nil)
			box := newCoverBadgeBox(cover, dot, canvas.NewRectangle(color.Transparent), canvas.NewRectangle(color.Transparent))
			box.setCoverSize(tc.iw, tc.ih)
			box.CreateRenderer().Layout(fyne.NewSize(160, cardCoverHeight+dotHitSize/2))
			gotX := dot.Position().X + dot.Size().Width/2
			gotY := dot.Position().Y + dot.Size().Height/2
			if gotX != tc.wantX || gotY != tc.wantY {
				t.Fatalf("dot center = (%v,%v), want (%v,%v)", gotX, gotY, tc.wantX, tc.wantY)
			}
		})
	}
}

func TestCoverGridKeepsShortRowsLeftAligned(t *testing.T) {
	layout := &coverGridLayout{minWidth: 148, height: 264, gap: 8}
	objects := make([]fyne.CanvasObject, 8)
	for i := range objects {
		objects[i] = canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	}
	layout.Layout(objects, fyne.NewSize(1100, 500))
	if got := objects[7].Position().X; got != 0 {
		t.Fatalf("last row starts at %v, want left aligned at 0", got)
	}
}

func withLocalAZW3(t *testing.T, b *model.Book) *model.Book {
	t.Helper()
	path := filepath.Join(t.TempDir(), b.BookID+".azw3")
	if err := os.WriteFile(path, []byte("azw3"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.Staged = path
	b.LocalAZW3 = true
	return b
}

func TestCardUpdateDotOnlyForStaleBooks(t *testing.T) {
	u := newTestUI(t)
	stale := newBookCard(u, withLocalAZW3(t, &model.Book{BookID: "b1", Title: "旧缓存", Stale: true}))
	if !stale.dot.Visible() {
		t.Fatal("stale book has no update dot")
	}
	current := newBookCard(u, &model.Book{BookID: "b2", Title: "当前缓存"})
	if current.dot.Visible() {
		t.Fatal("current book shows update dot")
	}
	if !needsUpdate(&model.Book{Status: "有更新"}) {
		t.Fatal("有更新 status does not trigger update dot")
	}
}

func TestDetailLineShowsPublicCount(t *testing.T) {
	line := bookDetailLine(&model.Book{Title: "书", WereadNotes: 2, PublicNotes: 3}, "")
	if !strings.Contains(line, "云端2") || !strings.Contains(line, "书友3") {
		t.Fatalf("detail line = %q", line)
	}
}

func TestUpdateBookDisplayRefreshesCounts(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "书"}
	u.catalog = []*model.Book{b}
	u.renderCatalog()
	b.WereadNotes = 2
	b.PublicNotes = 3
	b.LocalNotes = 1
	b.LocalPublicNotes = 4
	u.updateBookDisplay(b)
	card := u.cards["b1"]
	if card == nil || card.mineCount.text.Text != "我2" || card.friendCount.text.Text != "友3" {
		t.Fatalf("card counts = %#v", card)
	}
	if !strings.Contains(u.detailBar.Text, "云端2") || !strings.Contains(u.detailBar.Text, "书友3") {
		t.Fatalf("detail = %q", u.detailBar.Text)
	}
}

func TestDotButtonTapped(t *testing.T) {
	called := false
	d := newDotButton(hex("#ef4444"), func() { called = true })
	d.Tapped(&fyne.PointEvent{})
	if !called {
		t.Fatal("dot tap did not invoke update action")
	}
}

func TestCountBadgeIcons(t *testing.T) {
	for _, kind := range []string{"friend", "own"} {
		res := countIcon(kind, color.NRGBA{R: 0x0e, G: 0xa5, B: 0xe9, A: 0xff})
		if res == nil {
			t.Fatalf("%s icon is nil", kind)
		}
		img, err := png.Decode(bytes.NewReader(res.Content()))
		if err != nil || img.Bounds().Dx() != 24 || img.Bounds().Dy() != 24 {
			t.Fatalf("%s icon = %v, %v", kind, img, err)
		}
	}
}

func TestCardFitsMinimumWidth(t *testing.T) {
	u := newTestUI(t)
	card := newBookCard(u, &model.Book{
		BookID: "b1", Title: "很长很长的书名测试卡片宽度",
		WereadNotes: 99, PublicNotes: 99, LocalNotes: 99, LocalPublicNotes: 99,
	})
	if size := card.MinSize(); size.Width > 148 {
		t.Fatalf("card min width = %.1f, want <= 148", size.Width)
	}
}

func TestBadgeDotsFollowCountDirection(t *testing.T) {
	u := newTestUI(t)
	red := color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	blue := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}
	cloudMore := newBookCard(u, withLocalAZW3(t, &model.Book{
		BookID: "b1", WereadNotes: 2, LocalNotes: 1, PublicNotes: 3, LocalPublicNotes: 1,
	}))
	if !cloudMore.dot.Visible() || !cloudMore.mineCount.dot.Visible() || !cloudMore.friendCount.dot.Visible() {
		t.Fatal("mismatch dots missing")
	}
	if cloudMore.mineCount.dot.FillColor != red || cloudMore.friendCount.dot.FillColor != red {
		t.Fatal("cloud surplus must use red dots")
	}
	localMore := newBookCard(u, withLocalAZW3(t, &model.Book{
		BookID: "b2", WereadNotes: 1, LocalNotes: 2, PublicNotes: 2, LocalPublicNotes: 2,
	}))
	if !localMore.dot.Visible() || !localMore.mineCount.dot.Visible() {
		t.Fatal("any mismatch must show cover red dot and own blue dot")
	}
	if localMore.mineCount.dot.FillColor != blue {
		t.Fatal("local surplus must use blue dot")
	}
	noLocal := newBookCard(u, &model.Book{BookID: "b3", WereadNotes: 2, LocalNotes: 1})
	if noLocal.dot.Visible() || noLocal.mineCount.dot.Visible() || noLocal.friendCount.dot.Visible() {
		t.Fatal("non-local book must not show mismatch dots")
	}
}

func TestSyncQueueShortestFirst(t *testing.T) {
	books := []*model.Book{
		{BookID: "2", Title: "需要重建", Stale: true, EPUBPath: "x.epub"},
		{BookID: "3", Title: "仅笔记差异", WereadNotes: 1, LocalNotes: 2, EPUBPath: "x.epub"},
		{BookID: "1", Title: "已同步", WereadNotes: 1, LocalNotes: 1, PublicNotes: 1, LocalPublicNotes: 1},
	}
	got := syncQueue(books)
	if len(got) != 2 || got[0].book.BookID != "3" || got[0].direction != syncUpload ||
		got[1].book.BookID != "2" || got[1].direction != syncDownload {
		t.Fatalf("queue = %#v", got)
	}
}

func TestEditModeCoverBadgesAndDimState(t *testing.T) {
	u := newTestUI(t)
	local := withLocalAZW3(t, &model.Book{BookID: "b1", Title: "本地书", Stale: true})
	remote := &model.Book{BookID: "b2", Title: "云端书", Status: "未下载"}
	u.applyCatalog([]*model.Book{local, remote})
	u.enterEditMode()
	t.Cleanup(u.exitEditMode)
	localCard := u.cards["b1"]
	remoteCard := u.cards["b2"]
	if localCard == nil || remoteCard == nil {
		t.Fatal("cards missing")
	}
	if !localCard.editMode || !remoteCard.editMode {
		t.Fatal("edit mode not applied to all cards")
	}
	if !localCard.remove.Visible() || localCard.download.Visible() {
		t.Fatal("local card must show delete badge, not download")
	}
	if localCard.dot.Visible() {
		t.Fatal("update dot must hide in edit mode")
	}
	if !remoteCard.download.Visible() || remoteCard.remove.Visible() {
		t.Fatal("non-local card must keep download badge, no delete badge")
	}
	if remoteCard.cover.Translucency == 0 {
		t.Fatal("non-local cover was not dimmed")
	}
	if !u.editDoneBtn.Visible() {
		t.Fatal("done button not shown")
	}
	u.exitEditMode()
	if localCard.remove.Visible() || u.editDoneBtn.Visible() {
		t.Fatal("edit mode did not exit cleanly")
	}
	if !localCard.dot.Visible() {
		t.Fatal("update dot not restored after edit mode")
	}
}

func TestDeleteClearsCoverAndCountDots(t *testing.T) {
	u := newTestUI(t)
	b := withLocalAZW3(t, &model.Book{
		BookID: "b1", Title: "书", Stale: true,
		WereadNotes: 2, LocalNotes: 1, PublicNotes: 3, LocalPublicNotes: 1,
	})
	u.applyCatalog([]*model.Book{b})
	card := u.cards["b1"]
	if !card.dot.Visible() || !card.mineCount.dot.Visible() || !card.friendCount.dot.Visible() {
		t.Fatal("mismatch dots missing before delete")
	}
	u.applyKindleDeleted(b)
	if card.dot.Visible() || card.mineCount.dot.Visible() || card.friendCount.dot.Visible() {
		t.Fatal("status dots still visible after delete")
	}
	if !card.download.Visible() {
		t.Fatal("download badge not shown after delete")
	}
	if card.cover.Translucency == 0 {
		t.Fatal("cover not dimmed after delete")
	}
}

func TestRequestCancelTracksActiveJob(t *testing.T) {
	u := newTestUI(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &job{book: &model.Book{BookID: "b1", Title: "三体"}, target: "kindle", ctx: ctx, cancel: cancel}
	u.jobsMu.Lock()
	u.active = j
	u.jobsMu.Unlock()
	if !u.requestCancel(j) {
		t.Fatal("active job was not cancellable")
	}
	if ctx.Err() == nil {
		t.Fatal("cancel func was not called")
	}
	u.jobsMu.Lock()
	requested := j.cancelRequested
	u.active = nil
	u.jobsMu.Unlock()
	if !requested {
		t.Fatal("cancel intent was not recorded")
	}
	if u.requestCancel(j) {
		t.Fatal("retired job must not be cancellable")
	}
}

func TestBookDetailShowsDownloadHintForUnbuiltBook(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{BookID: "b1", Title: "三体", Author: "刘慈欣"}
	u.showBookDetail(b, detailOverview)
	u.detail.gen.Add(1) // stop the async cache load from replacing the book
	u.detail.renderOverview()
	if !u.detail.downloadHint.Visible() {
		t.Fatal("unbuilt book must show the download hint")
	}

	built := newTestUI(t)
	bb := &model.Book{BookID: "b2", Title: "三体 II", Author: "刘慈欣", CacheDir: t.TempDir()}
	built.showBookDetail(bb, detailOverview)
	built.detail.gen.Add(1)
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
	b := &model.Book{BookID: "b1", Title: "三体", InWeRead: true, CacheDir: t.TempDir()}
	if p, ok := planSync(b); !ok || p.direction != syncDownload {
		t.Fatalf("new downloaded book plan = %#v ok=%v", p, ok)
	}
	b.PublicCached = true
	if _, ok := planSync(b); ok {
		t.Fatal("a completed empty public cache must not queue again")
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
}

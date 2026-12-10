package gui

import (
	"image"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// countVisibleNodes walks renderer objects (not the hidden/widget flags of
// ancestors) and counts what the software painter would actually visit.
func countVisibleNodes(obj fyne.CanvasObject) int {
	if obj == nil || !obj.Visible() {
		return 0
	}
	n := 1
	switch o := obj.(type) {
	case fyne.Widget:
		r := test.WidgetRenderer(o)
		for _, child := range r.Objects() {
			n += countVisibleNodes(child)
		}
	case *fyne.Container:
		for _, child := range o.Objects {
			n += countVisibleNodes(child)
		}
	}
	return n
}

func compactCardBook() *model.Book {
	return &model.Book{
		BookID: "b1", Title: "三体", Author: "刘慈欣",
		LocalAZW3: true, PublicNotes: 3, WereadNotes: 2,
		LocalPublicNotes: 2, LocalNotes: 2,
	}
}

func TestCompactCardVisibleNodeBudget(t *testing.T) {
	old := legacyCardTree
	legacyCardTree = false
	t.Cleanup(func() { legacyCardTree = old })

	u := newTestUI(t)
	b := compactCardBook()
	card := newBookCard(u, b)
	// The dual progress rows add a label, track and fill per source. Keep the
	// compact card under the same order of magnitude; the legacy tree is
	// still required to be visibly heavier below.
	if nodes := countVisibleNodes(card); nodes > 25 {
		t.Fatalf("placeholder card has %d visible nodes, want <25", nodes)
	} else {
		t.Logf("placeholder card nodes: %d", nodes)
	}

	card.showCover(image.NewRGBA(image.Rect(0, 0, 600, 900)))
	nodes := countVisibleNodes(card)
	if nodes > 25 {
		t.Fatalf("loaded card has %d visible nodes, want <25", nodes)
	}
	t.Logf("loaded card nodes: %d (legacy baseline was 30)", nodes)

	// The fallback must still work, but it should be visibly heavier. This
	// keeps the flag honest: a regression that silently reverts the compact
	// renderer would fail here.
	legacyCardTree = true
	legacy := newBookCard(u, b)
	legacy.showCover(image.NewRGBA(image.Rect(0, 0, 600, 900)))
	legacyNodes := countVisibleNodes(legacy)
	if legacyNodes <= nodes {
		t.Fatalf("legacy card has %d nodes, compact has %d; expected the fallback to be heavier", legacyNodes, nodes)
	}
	t.Logf("legacy card nodes: %d", legacyNodes)
}

func TestCardIsOnlyHoverTarget(t *testing.T) {
	old := legacyCardTree
	legacyCardTree = false
	t.Cleanup(func() { legacyCardTree = old })

	u := newTestUI(t)
	card := newBookCard(u, compactCardBook())
	if _, ok := any(card).(desktop.Hoverable); !ok {
		t.Fatal("card must remain desktop.Hoverable")
	}
	badges := map[string]any{
		"update dot":   card.dot,
		"download":     card.download,
		"friend count": card.friendCount,
		"mine count":   card.mineCount,
	}
	for name, badge := range badges {
		if _, ok := badge.(desktop.Hoverable); ok {
			t.Fatalf("%s must not be desktop.Hoverable; it steals MouseOut from the card", name)
		}
		if _, ok := badge.(fyne.Tappable); !ok {
			t.Fatalf("%s lost its Tappable action", name)
		}
	}
}

func TestBadgeHoverKeepsCardHovered(t *testing.T) {
	old := legacyCardTree
	legacyCardTree = false
	t.Cleanup(func() { legacyCardTree = old })

	u := newTestUI(t)
	b := compactCardBook()
	b.PublicNotes = 5 // keep the update dot visible over the cover
	card := newBookCard(u, b)
	card.hoverDwell = 10 * time.Millisecond

	c := test.NewCanvas()
	c.SetPadded(false)
	c.SetContent(card)
	c.Resize(fyne.NewSize(cardMinWidth, cardMinHeight))

	hoverFill := theme.Color(theme.ColorNameHover)
	test.MoveMouse(c, fyne.NewPos(70, 80)) // over the cover
	time.Sleep(30 * time.Millisecond)
	if card.bg.FillColor != hoverFill {
		t.Fatalf("card did not enter hover: fill=%v", card.bg.FillColor)
	}

	// The update badge sits in the cover's top-right slot. Entering it must
	// keep the card hovered instead of firing MouseOut and flickering the fill.
	test.MoveMouse(c, fyne.NewPos(112, 20))
	if card.bg.FillColor != hoverFill {
		t.Fatalf("hovering a badge dropped card hover: fill=%v", card.bg.FillColor)
	}

	test.MoveMouse(c, fyne.NewPos(cardMinWidth+40, cardMinHeight+40))
	if card.bg.FillColor != theme.Color(theme.ColorNameInputBackground) {
		t.Fatalf("leaving the card did not restore the base fill: fill=%v", card.bg.FillColor)
	}
}

// TestCompactCardArtCachesThemeAndState guards the cache key: a theme or
// download-state change must produce a different cover bitmap, not reuse the
// previous theme's pixels.
func TestHoverShadowIsSingleAndClears(t *testing.T) {
	old := legacyCardTree
	legacyCardTree = false
	t.Cleanup(func() { legacyCardTree = old })

	u := newTestUI(t)
	first := newBookCard(u, compactCardBook())
	first.showHover()
	if !first.hoverShown || first.bg.Shadow.BlurRadius == 0 {
		t.Fatal("hover did not paint the single shadow")
	}

	second := newBookCard(u, compactCardBook())
	second.book.BookID = "b2"
	second.showHover()
	if first.hoverShown {
		t.Fatal("second card did not clear the previous hover shadow")
	}
	if !second.hoverShown || second.bg.Shadow.BlurRadius == 0 {
		t.Fatal("second card lost its hover shadow")
	}
	if u.hoverCard != second {
		t.Fatal("hover owner was not transferred")
	}
	second.MouseOut()
	if second.hoverShown || second.bg.Shadow.BlurRadius != 0 || u.hoverCard != nil {
		t.Fatal("hover shadow did not clear")
	}
}

// TestCompactCardArtCachesThemeAndState guards the cache key: a theme or
// download-state change must produce a different cover bitmap, not reuse the
// previous theme's pixels.
func TestCompactCardArtCachesThemeAndState(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 600, 900))
	for i := range src.Pix {
		if i%4 == 3 {
			src.Pix[i] = 0xff
		}
	}
	dark := &model.Book{BookID: "b1", CoverURL: "u1", LocalAZW3: true, InWeRead: true}
	a := cardCoverArt(src, dark, true, 1)
	b := cardCoverArt(src, dark, false, 1)
	if a == nil || b == nil {
		t.Fatal("nil cover art")
	}
	if a == b {
		t.Fatal("light and dark cover art shared one cache entry")
	}
	missing := *dark
	missing.LocalAZW3 = false
	c := cardCoverArt(src, &missing, true, 1)
	if c == a {
		t.Fatal("local and not-downloaded cover art shared one cache entry")
	}
	if got := cardCoverArt(src, dark, true, 2); got == a {
		t.Fatal("1x and 2x cover art shared one cache entry")
	}
	if _, _, _, alpha := a.At(0, 0).RGBA(); alpha != 0 {
		t.Fatal("rounded corner is not transparent")
	}
	if _, _, _, alpha := a.At(a.Bounds().Dx()/2, a.Bounds().Dy()/2).RGBA(); alpha == 0 {
		t.Fatal("cover center is transparent")
	}
}

func TestCompactCountFormat(t *testing.T) {
	cases := map[int]string{
		0:         "0",
		9999:      "9999",
		10000:     "1万",
		12345:     "1.2万",
		9999999:   "999.9万",
		100000000: "1亿",
	}
	for n, want := range cases {
		if got := compactCount(n); got != want {
			t.Errorf("compactCount(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{0: "0", 9999: "9,999", 100000000: "100,000,000"} {
		if got := exactCount(n); got != want {
			t.Errorf("exactCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestThreeBadgesStayCompact(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{
		BookID: "b1", Title: "极端计数", HotNotes: 9999999,
		FriendNotes: 9999999, WereadNotes: 9999999,
	}
	card := newBookCard(u, b)
	defer card.tip.manager.Hide()
	card.Resize(fyne.NewSize(cardMinWidth, cardMinHeight))
	card.CreateRenderer().Layout(fyne.NewSize(cardMinWidth, cardMinHeight))
	if card.hotCount.text.Text != "热999.9万" ||
		card.friendCount.text.Text != "友999.9万" ||
		card.mineCount.text.Text != "我999.9万" {
		t.Fatalf("compact labels = %q/%q/%q", card.hotCount.text.Text,
			card.friendCount.text.Text, card.mineCount.text.Text)
	}
	if card.hotCount.Position().X+card.hotCount.Size().Width >
		card.friendCount.Position().X {
		t.Fatal("hot/friend badges overlap")
	}
	if card.friendCount.Position().X+card.friendCount.Size().Width >
		card.mineCount.Position().X {
		t.Fatal("friend/mine badges overlap")
	}
	w := card.hotCount.MinSize().Width + card.friendCount.MinSize().Width + card.mineCount.MinSize().Width + cardCountGapX*2
	t.Logf("badge widths %.1f/%.1f/%.1f total=%.1f card=%.1f", card.hotCount.MinSize().Width, card.friendCount.MinSize().Width, card.mineCount.MinSize().Width, w, cardMinWidth)
	if card.mineCount.Position().X+card.mineCount.Size().Width > cardMinWidth {
		t.Fatal("badges overflow the compact card")
	}
}

func TestCardTitleIsSingleLineEllipsis(t *testing.T) {
	title := "这是一个非常非常长的中文书名用来测试单行截断与省略号显示"
	got := cardTitle(title)
	if strings.ContainsRune(got, '\n') {
		t.Fatalf("cardTitle returned multiple lines: %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("cardTitle did not ellipsise: %q", got)
	}
}

func TestTitleMarqueeRotatesWindow(t *testing.T) {
	u := newTestUI(t)
	b := compactCardBook()
	b.Title = "这是一个非常非常长的中文书名用来测试悬停滚动展示完整书名"
	card := newBookCard(u, b)
	defer card.stopTitleMarquee()
	if len([]rune(card.titleFull)) <= card.titleFit {
		t.Fatalf("title unexpectedly fits: full=%d fit=%d", len([]rune(card.titleFull)), card.titleFit)
	}
	first := card.marqueeTitle()
	card.marqueeIdx = 1
	second := card.marqueeTitle()
	if first == second {
		t.Fatalf("marquee window did not move: %q", first)
	}
	if !strings.HasSuffix(first, "…") || !strings.HasSuffix(second, "…") {
		t.Fatalf("marquee window missing ellipsis: %q / %q", first, second)
	}
}

func TestCardReadingProgressShowsBothSources(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{
		BookID: "b1", Title: "进度", LocalAZW3: true,
		ReadingProgress: 42, LocalReadingProgress: 37,
		Transport: model.TransportUSB,
	}
	card := newBookCard(u, b)
	defer card.tip.manager.Hide()
	card.Resize(fyne.NewSize(cardMinWidth, cardMinHeight))
	card.CreateRenderer().Layout(fyne.NewSize(cardMinWidth, cardMinHeight))
	if !card.progressBars.Visible() {
		t.Fatal("progress bar is not visible for a local book")
	}
	if !card.progressBars.on || card.progressBars.value != 42 {
		t.Fatalf("progress = %d on=%v, want max(42,37)", card.progressBars.value, card.progressBars.on)
	}
	if got := nrgba(card.progressBars.fill.FillColor); got != nrgba(hex("#3b82f6")) {
		t.Fatalf("progress fill color = %v", got)
	}
	if got := card.progressBars.hoverText(); !strings.Contains(got, "42%") {
		t.Fatalf("hover = %q", got)
	}
	// A missing local mapping still uses the WeRead value.
	b.LocalReadingProgress = -1
	card.refreshReadingProgress()
	if !card.progressBars.Visible() || card.progressBars.value != 42 {
		t.Fatalf("unknown Kindle progress should keep the WeRead value")
	}
	// Neither source has a position: the grey-only bar must disappear.
	b.ReadingProgress = 0
	b.ReadingUpdated = 0
	b.LocalReadingProgress = 0
	card.refreshReadingProgress()
	if card.progressBars.Visible() {
		t.Fatal("progress bar shown when both sources are zero")
	}
	b.LocalAZW3 = false
	card.refreshReadingProgress()
	if card.progressBars.Visible() {
		t.Fatal("progress bar shown without a local build")
	}
}

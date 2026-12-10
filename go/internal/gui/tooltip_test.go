package gui

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func newTestTooltip(t *testing.T, delay time.Duration) *tooltipManager {
	t.Helper()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	m := newTooltipManager(nil, nil, delay)
	m.host.Resize(fyne.NewSize(800, 600))
	t.Cleanup(m.Hide)
	return m
}

func TestTooltipShowsSetTextAndHides(t *testing.T) {
	m := newTestTooltip(t, 0)
	m.MouseIn("AZW3：点击推送到 Kindle", fyne.NewPos(120, 160))
	if !m.shown || !m.host.Visible() {
		t.Fatal("tooltip did not show after MouseIn")
	}
	if m.bubble.text != "AZW3：点击推送到 Kindle" {
		t.Fatalf("tooltip text = %q", m.bubble.text)
	}
	if len(m.bubble.lines) == 0 || m.bubble.MinSize().Width <= 0 {
		t.Fatal("tooltip has no measured content")
	}

	m.Set("书友公开内容 3 条：点击查看")
	if m.bubble.text != "书友公开内容 3 条：点击查看" {
		t.Fatalf("Set did not update visible tooltip: %q", m.bubble.text)
	}

	m.MouseOut()
	if m.shown || m.host.Visible() {
		t.Fatal("tooltip still visible after MouseOut")
	}
	if m.bubble.text != "书友公开内容 3 条：点击查看" {
		t.Fatal("MouseOut should not discard the target text")
	}
}

func TestTooltipDelayCanBeAppliedWithoutWallClock(t *testing.T) {
	m := newTestTooltip(t, time.Hour)
	m.MouseIn("单击封面查看详情", fyne.NewPos(40, 40))
	if m.shown {
		t.Fatal("tooltip showed before the injected delay elapsed")
	}
	m.apply()
	if !m.shown {
		t.Fatal("apply did not show the pending tooltip")
	}
	m.MouseOut()
	m.apply()
	if m.shown {
		t.Fatal("cancelled tooltip appeared after MouseOut")
	}
}

func TestTooltipDismissHidesOnClickAndScroll(t *testing.T) {
	m := newTestTooltip(t, 0)
	m.MouseIn("我的笔记：点击查看", fyne.NewPos(40, 40))
	m.Dismiss()
	if m.shown || m.host.Visible() {
		t.Fatal("tooltip still visible after click dismissal")
	}
	m.MouseIn("我的笔记：点击查看", fyne.NewPos(40, 40))
	m.Scrolled(nil)
	if m.shown || m.host.Visible() {
		t.Fatal("tooltip still visible after scroll")
	}
}

func TestTooltipSuppressedWhenDetailSheetOpen(t *testing.T) {
	m := newTestTooltip(t, 0)
	m.blocked = func() bool { return true }
	m.MouseIn("《三体》：单击封面查看详情", fyne.NewPos(30, 30))
	if m.shown || m.host.Visible() {
		t.Fatal("tooltip must stay hidden while the detail sheet is open")
	}
}

func TestTooltipPositionFlipsAndClamps(t *testing.T) {
	area := fyne.NewSize(800, 600)
	bubble := fyne.NewSize(100, 24)

	if got := tooltipPosition(area, fyne.NewPos(200, 300), bubble); got != fyne.NewPos(214, 320) {
		t.Fatalf("normal position = %v", got)
	}
	if got := tooltipPosition(area, fyne.NewPos(780, 300), bubble); got.X != 666 {
		t.Fatalf("right-edge position = %v, want x=666", got)
	}
	if got := tooltipPosition(area, fyne.NewPos(200, 590), bubble); got.Y != 546 {
		t.Fatalf("bottom-edge position = %v, want y=546", got)
	}
	tiny := fyne.NewSize(100, 40)
	if got := tooltipPosition(tiny, fyne.NewPos(50, 20), bubble); got != fyne.NewPos(6, 6) {
		t.Fatalf("clamped position = %v, want (6,6)", got)
	}
}

func TestWrapTooltipTextPreservesContent(t *testing.T) {
	text := "AZW3：下载、转换并推送到 Kindle；队列中点击可取消"
	lines := wrapTooltipText(text, 96, tooltipTextSize)
	if len(lines) < 2 {
		t.Fatalf("long tooltip did not wrap: %#v", lines)
	}
	if strings.Join(lines, "") != text {
		t.Fatalf("wrapped lines lost text: %#v", lines)
	}
	for _, line := range lines {
		if w := fyne.MeasureText(line, tooltipTextSize, fyne.TextStyle{}).Width; w > 96 {
			t.Fatalf("line %q is %.1f wide, want <= 96", line, w)
		}
	}
	if got := wrapTooltipText("第一行\n第二行", 200, tooltipTextSize); len(got) != 2 {
		t.Fatalf("explicit newline lines = %#v", got)
	}
	if got := wrapTooltipText("   ", 200, tooltipTextSize); len(got) != 0 {
		t.Fatalf("empty tooltip lines = %#v", got)
	}
}

func TestTooltipBubbleStaysOutOfHitTesting(t *testing.T) {
	m := newTestTooltip(t, 0)
	m.MouseIn("单击封面查看详情", fyne.NewPos(40, 40))
	if _, ok := any(m.bubble).(desktop.Hoverable); ok {
		t.Fatal("tooltip bubble must not be hoverable or it would mask the card")
	}
	if _, ok := any(m.bubble).(fyne.Tappable); ok {
		t.Fatal("tooltip bubble must not accept taps")
	}
	if _, ok := any(m.bubble).(fyne.Scrollable); ok {
		t.Fatal("tooltip bubble must not consume scrolling")
	}
	if _, ok := any(m.bubble).(fyne.Focusable); ok {
		t.Fatal("tooltip bubble must not take focus")
	}
}

func TestTooltipThemeFollowsAppVariant(t *testing.T) {
	a := test.NewApp()
	t.Cleanup(a.Quit)
	m := newTooltipManager(nil, nil, 0)
	t.Cleanup(m.Hide)
	m.Set("《三体》：单击封面查看详情")

	a.Settings().SetTheme(newInkTheme(theme.VariantDark))
	m.bubble.applyStyle()
	dr, dg, db, _ := m.bubble.bg.FillColor.RGBA()

	a.Settings().SetTheme(newInkTheme(theme.VariantLight))
	m.bubble.applyStyle()
	lr, lg, lb, _ := m.bubble.bg.FillColor.RGBA()
	if dr == lr && dg == lg && db == lb {
		t.Fatal("tooltip background did not follow the light/dark theme")
	}
}

func TestCardHoverTextsAndAccessibilityLabels(t *testing.T) {
	u := newTestUI(t)
	b := &model.Book{
		BookID: "b1", Title: "三体", Author: "刘慈欣",
		WereadNotes: 2, PublicNotes: 3, HotNotes: 1, FriendNotes: 3, LocalNotes: 2, LocalPublicNotes: 1, LocalHotNotes: 1, LocalFriendNotes: 3,
	}
	card := newBookCard(u, b)
	if !strings.Contains(card.tip.text, "单击封面查看详情") {
		t.Fatalf("card hover text = %q", card.tip.text)
	}
	if !strings.Contains(card.download.tip.text, "下载") {
		t.Fatalf("download hover text = %q", card.download.tip.text)
	}
	if !strings.Contains(card.friendCount.tip.text, "友人内容") {
		t.Fatalf("friend hover text = %q", card.friendCount.tip.text)
	}
	if !strings.Contains(card.mineCount.tip.text, "我的微信读书笔记") {
		t.Fatalf("mine hover text = %q", card.mineCount.tip.text)
	}
	if card.dot == nil || !strings.Contains(card.dot.tip.text, "有更新") {
		t.Fatalf("update dot hover text = %#v", card.dot)
	}
	if card.tip.manager != u.tooltipManager() ||
		card.download.tip.manager != card.tip.manager ||
		card.hotCount.tip.manager != card.tip.manager ||
		card.friendCount.tip.manager != card.tip.manager ||
		card.mineCount.tip.manager != card.tip.manager ||
		card.dot.tip.manager != card.tip.manager {
		t.Fatal("card controls do not share the tooltip manager")
	}
	if got := card.hotCount.AccessibilityLabel(); got != "热点划线 1 条" {
		t.Fatalf("hot accessibility label = %q", got)
	}
	if got := card.friendCount.AccessibilityLabel(); got != "友人内容 3 条" {
		t.Fatalf("friend accessibility label = %q", got)
	}
	if got := card.mineCount.AccessibilityLabel(); got != "我的笔记 2 条" {
		t.Fatalf("mine accessibility label = %q", got)
	}
	if got := card.dot.AccessibilityLabel(); !strings.Contains(got, "有更新") {
		t.Fatalf("dot accessibility label = %q", got)
	}
	if got := card.download.AccessibilityLabel(); !strings.Contains(got, "下载") {
		t.Fatalf("download accessibility label = %q", got)
	}
}

func TestTooltipLayerSitsAboveWorkspace(t *testing.T) {
	u := newTestUI(t)
	card := newBookCard(u, &model.Book{BookID: "b1", Title: "三体"})
	root, ok := u.root.(*fyne.Container)
	if !ok {
		t.Fatalf("root is %T, want *fyne.Container", u.root)
	}
	if len(root.Objects) == 0 || root.Objects[len(root.Objects)-1] != card.tip.manager.host {
		t.Fatal("tooltip layer must be the last root stack child")
	}
}

func TestCardMouseOutRestoresToolbarHint(t *testing.T) {
	u := newTestUI(t)
	card := newBookCard(u, &model.Book{BookID: "b1", Title: "三体"})
	card.tip.manager.delay = time.Hour
	// Apply the hover state synchronously: the dwell timer runs its fyne.Do on
	// a separate goroutine under the test driver, so sleeping here would race.
	card.showHover()
	if !strings.Contains(u.hint.Text, "三体") {
		t.Fatalf("hover hint = %q", u.hint.Text)
	}
	card.MouseOut()
	if u.hint.Text != "单击封面查看详情" {
		t.Fatalf("restored hint = %q", u.hint.Text)
	}
}

package tui

import (
	"strings"
	"testing"

	termbox "github.com/nsf/termbox-go"
)

func keyEvent(key termbox.Key) termbox.Event {
	return termbox.Event{Type: termbox.EventKey, Key: key}
}

func runeEvent(ch rune) termbox.Event {
	return termbox.Event{Type: termbox.EventKey, Ch: ch}
}

func newScreen(items ...Item) *screen {
	return &screen{app: &App{}, items: items, catalog: true}
}

func TestCatalogNavigationClampsAtBounds(t *testing.T) {
	s := newScreen(
		Item{ID: "a", Title: "A"},
		Item{ID: "b", Title: "B"},
		Item{ID: "c", Title: "C"},
	)

	s.handleCatalog(keyEvent(termbox.KeyArrowUp))
	if s.cursor != 0 {
		t.Fatalf("cursor after up at top = %d", s.cursor)
	}
	for i := 0; i < 5; i++ {
		s.handleCatalog(keyEvent(termbox.KeyArrowDown))
	}
	if s.cursor != 2 {
		t.Fatalf("cursor after down past end = %d", s.cursor)
	}
	s.handleCatalog(keyEvent(termbox.KeyPgup))
	if s.cursor != 0 {
		t.Fatalf("cursor after pgup = %d", s.cursor)
	}
	s.handleCatalog(keyEvent(termbox.KeyPgdn))
	if s.cursor != 2 {
		t.Fatalf("cursor after pgdn = %d", s.cursor)
	}
}

func TestCatalogNavigationEmptyListStaysAtZero(t *testing.T) {
	s := newScreen()
	s.handleCatalog(keyEvent(termbox.KeyArrowDown))
	s.handleCatalog(keyEvent(termbox.KeyPgdn))
	if s.cursor != 0 {
		t.Fatalf("empty cursor = %d", s.cursor)
	}
}

func TestCatalogQuitKeys(t *testing.T) {
	for _, ev := range []termbox.Event{runeEvent('q'), runeEvent('Q'), keyEvent(termbox.KeyCtrlC)} {
		s := newScreen(Item{ID: "a"})
		s.handleCatalog(ev)
		if !s.quit {
			t.Fatalf("key %#v did not quit", ev)
		}
	}
}

func TestCatalogNotesConfirmationAndCancel(t *testing.T) {
	action := func(Item) error { return nil }
	s := newScreen(Item{ID: "a", Title: "三体", NewNotes: 3})
	s.app.Notes = action

	s.handleCatalog(runeEvent('s'))
	if s.confirm == nil || !strings.Contains(s.confirm.label, "3") {
		t.Fatalf("confirm = %#v", s.confirm)
	}
	s.handleCatalog(runeEvent('n'))
	if s.confirm != nil || s.message != "已取消" {
		t.Fatalf("cancel state = %#v message=%q", s.confirm, s.message)
	}
}

func TestCatalogNotesWithoutNewNotesDoesNotPrompt(t *testing.T) {
	s := newScreen(Item{ID: "a", Title: "三体"})
	s.app.Notes = func(Item) error { return nil }
	s.handleCatalog(runeEvent('s'))
	if s.confirm != nil {
		t.Fatal("prompted with zero new notes")
	}
	if s.message != "没有新笔记" {
		t.Fatalf("message = %q", s.message)
	}
}

func TestDetailOpenWrapsAndEscapeCloses(t *testing.T) {
	s := newScreen(Item{ID: "a", Title: "三体"})
	s.app.Detail = func(Item) string { return "第一行\n第二行" }
	s.openDetail()
	if len(s.detail) == 0 {
		t.Fatal("detail did not open")
	}
	s.handleDetail(runeEvent('x'))
	s.handleDetail(keyEvent(termbox.KeyEsc))
	if s.detail != nil || s.detailScroll != 0 {
		t.Fatalf("detail after esc = %#v scroll=%d", s.detail, s.detailScroll)
	}
}

func TestDetailScrollClampsToContent(t *testing.T) {
	s := newScreen()
	s.detail = []string{"a", "b"}
	s.handleDetail(keyEvent(termbox.KeyArrowUp))
	if s.detailScroll != 0 {
		t.Fatalf("scroll after up = %d", s.detailScroll)
	}
	s.handleDetail(keyEvent(termbox.KeyArrowDown))
	if s.detailScroll < 0 || s.detailScroll > len(s.detail) {
		t.Fatalf("scroll after down = %d", s.detailScroll)
	}
}

func TestApplyItemsKeepsSelectionByID(t *testing.T) {
	s := newScreen(Item{ID: "a"}, Item{ID: "b"}, Item{ID: "c"})
	s.cursor = 2
	s.applyItems([]Item{{ID: "x"}, {ID: "c"}})
	if s.cursor != 1 {
		t.Fatalf("cursor after keeping c = %d", s.cursor)
	}
	s.applyItems([]Item{{ID: "x"}, {ID: "y"}})
	if s.cursor != 1 {
		t.Fatalf("cursor after clamp = %d", s.cursor)
	}
	s.applyItems(nil)
	if s.cursor != 0 {
		t.Fatalf("cursor after empty = %d", s.cursor)
	}
}

func TestStatusColorAndIndicators(t *testing.T) {
	if statusColor("微信读书已登录", "Kindle 已连接") != termbox.ColorGreen {
		t.Fatal("connected status is not green")
	}
	if statusColor("微信读书未登录", "Kindle 已连接") != termbox.ColorYellow {
		t.Fatal("logged-out status is not yellow")
	}
	if statusColor("微信读书已登录", "Kindle 未连接") != termbox.ColorYellow {
		t.Fatal("disconnected status is not yellow")
	}
	if spinner(0) != "|" || spinner(1) != "/" || spinner(2) != "-" || spinner(3) != "\\" || spinner(4) != "|" {
		t.Fatal("spinner frames are wrong")
	}
	if mark(true) != "✓" || mark(false) != "·" {
		t.Fatal("mark glyphs are wrong")
	}
}

func TestJoinColumnsKeepsDisplayOrder(t *testing.T) {
	if got := joinColumns([]string{"书名", "作者", "✓"}); got != "书名  作者  ✓" {
		t.Fatalf("joinColumns = %q", got)
	}
}

func TestLoginWithoutHandlerReportsConfigError(t *testing.T) {
	s := newScreen()
	s.catalog = false
	s.startLogin()
	if s.loginErr != "未配置登录入口" {
		t.Fatalf("loginErr = %q", s.loginErr)
	}
}

func TestLoginQuitSetsQuit(t *testing.T) {
	s := newScreen()
	s.catalog = false
	s.handleLogin(runeEvent('q'))
	if !s.quit {
		t.Fatal("q did not quit login screen")
	}
	s = newScreen()
	s.catalog = false
	s.handleLogin(keyEvent(termbox.KeyCtrlC))
	if !s.quit {
		t.Fatal("ctrl-c did not quit login screen")
	}
}

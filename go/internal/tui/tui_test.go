package tui

import (
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

func TestFitRespectsDisplayWidth(t *testing.T) {
	got := fit("很长的中文书名测试", 8)
	if runewidth.StringWidth(got) > 8 {
		t.Fatalf("fit width = %d for %q", runewidth.StringWidth(got), got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("fit should ellipsize: %q", got)
	}
	if fit("abc", 3) != "abc" {
		t.Fatal("fit changed a fitting string")
	}
}

func TestWrapDisplay(t *testing.T) {
	lines := wrapDisplay("abcdef", 3)
	if len(lines) != 2 || lines[0] != "abc" || lines[1] != "def" {
		t.Fatalf("wrapDisplay = %#v", lines)
	}
}

func TestPadCenterDisplayWidth(t *testing.T) {
	if got := pad("书", 6); runewidth.StringWidth(got) != 6 {
		t.Fatalf("pad width = %d", runewidth.StringWidth(got))
	}
	if got := center("✓", 4); runewidth.StringWidth(got) != 4 {
		t.Fatalf("center width = %d", runewidth.StringWidth(got))
	}
}

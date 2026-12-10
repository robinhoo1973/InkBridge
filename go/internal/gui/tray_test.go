package gui

import (
	"testing"
)

func TestTrayMenuIsCompactAndGrouped(t *testing.T) {
	u := newTestUI(t)
	menu := u.trayMenu()
	if len(menu.Items) != 6 {
		t.Fatalf("tray items = %d, want 6", len(menu.Items))
	}
	want := []string{"显示窗口", "使用引导", "应用设置", "", "关于应用", "退出应用"}
	for i, label := range want {
		got := menu.Items[i].Label
		if label == "" {
			if got != "" {
				t.Fatalf("item %d = %q, want separator", i, got)
			}
			continue
		}
		if got != label {
			t.Fatalf("item %d = %q, want %q", i, got, label)
		}
		if menu.Items[i].Icon == nil {
			t.Fatalf("item %q has no icon", label)
		}
	}
	settings := menu.Items[2].ChildMenu
	if settings == nil || len(settings.Items) != 5 {
		t.Fatalf("settings submenu = %#v", settings)
	}
	for _, item := range settings.Items {
		if item.Icon == nil {
			t.Fatalf("settings item %q has no icon", item.Label)
		}
	}
	if !menu.Items[len(menu.Items)-1].IsQuit {
		t.Fatal("last tray item is not the quit action")
	}
}

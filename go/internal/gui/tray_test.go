package gui

import "testing"

func TestTrayMenuIsCompactAndGrouped(t *testing.T) {
	u := newTestUI(t)
	menu := u.trayMenu()
	if len(menu.Items) != 5 {
		t.Fatalf("tray items = %d, want 5", len(menu.Items))
	}
	want := []string{"显示窗口", "应用设置", "", "关于应用", "退出应用"}
	for i, label := range want {
		if menu.Items[i].Label != label {
			t.Fatalf("item %d = %q, want %q", i, menu.Items[i].Label, label)
		}
	}
	for i, item := range menu.Items {
		if item.IsSeparator {
			continue
		}
		if item.Icon == nil {
			t.Fatalf("item %q has no icon", item.Label)
		}
		if i < 4 && len([]rune(item.Label)) != 4 {
			t.Fatalf("item %q is not four characters", item.Label)
		}
	}
	settings := menu.Items[1].ChildMenu
	if settings == nil || len(settings.Items) != 3 {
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

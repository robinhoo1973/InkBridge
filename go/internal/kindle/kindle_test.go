package kindle

import "testing"

func TestParseLsblkNestedChildren(t *testing.T) {
	data := []byte(`{"blockdevices":[{"name":"sda","label":null,"children":[{"name":"sda1","label":"Kindle","mountpoint":"/media/user/Kindle","children":[]}]}]}`)
	part, ok := parseLsblk(data)
	if !ok || part.Dev != "/dev/sda1" || part.Mount != "/media/user/Kindle" {
		t.Fatalf("parseLsblk = %#v, %v", part, ok)
	}
}

func TestParseLsblkMountpointsList(t *testing.T) {
	data := []byte(`{"blockdevices":[{"name":"sdb1","label":"Kindle","mountpoint":null,"mountpoints":["/run/media/u/Kindle",null]}]}`)
	part, ok := parseLsblk(data)
	if !ok || part.Mount != "/run/media/u/Kindle" {
		t.Fatalf("parseLsblk = %#v, %v", part, ok)
	}
}

func TestKindleDriveFromMask(t *testing.T) {
	mask := uint32(1<<1 | 1<<3 | 1<<4) // B:, D:, E:
	labels := map[byte]string{'B': "Backup", 'D': "Books", 'E': "Kindle"}
	drive, ok := kindleDriveFromMask(mask, func(letter byte) (string, bool) {
		label, found := labels[letter]
		return label, found
	})
	if !ok || drive != `E:\` {
		t.Fatalf("kindleDriveFromMask = %q, %v; want E:\\, true", drive, ok)
	}
	if drive, ok := kindleDriveFromMask(mask, func(byte) (string, bool) { return "", false }); ok || drive != "" {
		t.Fatalf("kindleDriveFromMask skipped all drives = %q, %v; want empty, false", drive, ok)
	}
}

func TestIsKindleVolumeLabel(t *testing.T) {
	for label, want := range map[string]bool{
		"Kindle":              true,
		"kindle":              true,
		"My Kindle":           true,
		"Kindle Paperwhite":   true,
		"KINDLE":              true,
		"Books":               false,
		"":                    false,
		"Kindle backup drive": true,
	} {
		if got := isKindleVolumeLabel(label); got != want {
			t.Errorf("isKindleVolumeLabel(%q) = %v, want %v", label, got, want)
		}
	}
}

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

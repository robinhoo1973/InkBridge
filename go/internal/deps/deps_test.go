package deps

import "testing"

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		got, min string
		want     bool
	}{
		{"v22.22.0", "22.13.0", true},
		{"v22.12.9", "22.13.0", false},
		{"22.13.0", "22.13.0", true},
		{"24.0.1", "22.13.0", true},
	}
	for _, c := range cases {
		if got := versionAtLeast(c.got, c.min); got != c.want {
			t.Errorf("versionAtLeast(%q,%q)=%v want %v", c.got, c.min, got, c.want)
		}
	}
}

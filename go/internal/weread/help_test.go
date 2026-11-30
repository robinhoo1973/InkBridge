package weread

import (
	"strings"
	"testing"
)

func TestAPIDisabled(t *testing.T) {
	cases := map[string]bool{
		"微信读书 API 未开启":      true,
		"API key missing":   true,
		"skill not enabled": true,
		"network timeout":   false,
		"login required":    false,
		"接口未开通，请重试":         true,
	}
	for in, want := range cases {
		if got := APIDisabled(in); got != want {
			t.Fatalf("APIDisabled(%q) = %v, want %v", in, got, want)
		}
	}
	if got := LoginFailureHelp("API 未开启"); !strings.Contains(got, "微信读书 API 未开启") {
		t.Fatalf("LoginFailureHelp missing help: %q", got)
	}
}

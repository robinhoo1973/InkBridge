package cloud

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robinhoo1973/go-sendtokindle"
)

func TestMatchTargetRequiresOneDevice(t *testing.T) {
	devices := []sendtokindle.OwnedDevice{
		{Name: "Kindle Oasis", Serial: "G0001"},
		{Name: "Kindle Paperwhite", Serial: "G0002"},
	}
	if serial, err := matchTarget(devices, "G0001"); err != nil || serial != "G0001" {
		t.Fatalf("serial=%q err=%v", serial, err)
	}
	if _, err := matchTarget(devices, "Kindle"); err == nil {
		t.Fatal("ambiguous name match must be rejected")
	}
	if _, err := matchTarget(devices, "missing"); err == nil {
		t.Fatal("missing target must be rejected")
	}
}

func TestUnauthorizedSenderDoesNotTouchNetwork(t *testing.T) {
	s := New(Config{CredentialPath: filepath.Join(t.TempDir(), "missing.json"), Target: "K"})
	if s.Authorized() {
		t.Fatal("missing credential reported authorized")
	}
	if _, err := s.SendFile(context.Background(), "missing.epub", "t", "a", "K"); err == nil ||
		!strings.Contains(err.Error(), "授权") {
		t.Fatalf("send error = %v", err)
	}
}

func TestStartAuthBuildsAmazonURL(t *testing.T) {
	a, err := StartAuth()
	if err != nil {
		t.Fatal(err)
	}
	if a.Verifier == "" || !strings.Contains(a.URL, "amazon.com") || !strings.Contains(a.URL, "openid") {
		t.Fatalf("auth = %#v", a)
	}
	if _, err := sendtokindle.AuthorizationCode("https://www.amazon.com/gp/sendtokindle"); err == nil {
		t.Fatal("missing authorization code accepted")
	}
}

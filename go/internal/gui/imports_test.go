package gui

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNoDirectWeReadOrKindleImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, imp := range strings.Split(string(out), "\n") {
		switch {
		case imp == "github.com/robinhoo1973/InkBridge/go/internal/weread",
			imp == "github.com/robinhoo1973/go-kindle",
			strings.HasPrefix(imp, "github.com/robinhoo1973/go-kindle/"),
			strings.HasPrefix(imp, "github.com/robinhoo1973/go-epub"),
			strings.HasPrefix(imp, "github.com/robinhoo1973/go-weread-epub"),
			strings.HasPrefix(imp, "github.com/robinhoo1973/go-state"):
			t.Fatalf("gui must go through service, direct import %s", imp)
		}
	}
}

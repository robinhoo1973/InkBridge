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
		switch imp {
		case "github.com/robinhoo1973/InkBridge/go/internal/weread",
			"github.com/robinhoo1973/InkBridge/go/internal/kindle":
			t.Fatalf("gui must go through service, direct import %s", imp)
		}
	}
}

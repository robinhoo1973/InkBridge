package clippings

import (
	"os/exec"
	"strings"
	"testing"
)

const modulePrefix = "github.com/robinhoo1973/InkBridge/go/"

func TestNoAppDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	self := modulePrefix + "internal/clippings"
	for _, dep := range strings.Split(string(out), "\n") {
		if dep == "" || dep == self {
			continue
		}
		if strings.HasPrefix(dep, modulePrefix) {
			t.Fatalf("clippings must stay a leaf package, imports %s", dep)
		}
	}
}

package epub

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNoNetworkOrWereadDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, dep := range strings.Split(string(out), "\n") {
		switch {
		case dep == "net/http":
			t.Fatal("epub local package must not import net/http")
		case strings.HasPrefix(dep, "github.com/robinhoo1973/InkBridge/go/internal/weread"):
			t.Fatalf("epub local package must not import %s", dep)
		case dep == "github.com/robinhoo1973/InkBridge/go/internal/model":
			t.Fatal("epub local package must not import the app model")
		}
	}
}

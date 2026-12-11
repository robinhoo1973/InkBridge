package appopts

import (
	"flag"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/service"
)

func TestRegisterCommonFlags(t *testing.T) {
	t.Setenv("INKBRIDGE_NO_AUTO_LOGIN", "")
	var opts service.Options
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	flags := Register(fs, &opts)
	want := map[string]string{
		"root":         "",
		"state-dir":    "",
		"settings":     "",
		"keep-mounted": "false",
		"local-only":   "false",
		"version":      "false",
		"gui":          "false",
		"foreground":   "false",
	}
	seen := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		wantDefault, ok := want[f.Name]
		if !ok {
			t.Fatalf("unexpected flag -%s", f.Name)
		}
		seen[f.Name] = true
		if f.DefValue != wantDefault {
			t.Fatalf("-%s default = %q, want %q", f.Name, f.DefValue, wantDefault)
		}
	})
	for name := range want {
		if !seen[name] {
			t.Fatalf("missing flag -%s", name)
		}
	}
	if flags.ShowVersion || flags.GUI || flags.Foreground {
		t.Fatalf("boolean switches defaulted true: %#v", flags)
	}
}

func TestRegisterParsesValues(t *testing.T) {
	t.Setenv("INKBRIDGE_NO_AUTO_LOGIN", "")
	var opts service.Options
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	flags := Register(fs, &opts)
	err := fs.Parse([]string{
		"-root", "/kindle", "-state-dir", "/state", "-settings", "/w.lua",
		"-keep-mounted", "-local-only", "-version", "-gui", "-foreground",
	})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Root != "/kindle" || opts.StateDir != "/state" || opts.Settings != "/w.lua" {
		t.Fatalf("string options = %#v", opts)
	}
	if !opts.KeepMount || !opts.LocalOnly {
		t.Fatalf("bool options = %#v", opts)
	}
	if !flags.ShowVersion || !flags.GUI || !flags.Foreground {
		t.Fatalf("switches = %#v", flags)
	}
}

func TestLocalOnlyDefaultsFromEnvironment(t *testing.T) {
	t.Setenv("INKBRIDGE_NO_AUTO_LOGIN", "1")
	var opts service.Options
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	Register(fs, &opts)
	if !opts.LocalOnly {
		t.Fatal("INKBRIDGE_NO_AUTO_LOGIN=1 must default -local-only to true")
	}
	if err := fs.Parse([]string{"-local-only=false"}); err != nil {
		t.Fatal(err)
	}
	if opts.LocalOnly {
		t.Fatal("explicit -local-only=false must override the environment")
	}
}

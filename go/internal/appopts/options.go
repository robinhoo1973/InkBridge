// Package appopts registers the desktop/service options shared by the shipped
// binary and the non-shipped e2e GUI command.
package appopts

import (
	"flag"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/service"
)

// Flags are the compatibility switches that are accepted but not interpreted
// by every caller.
type Flags struct {
	ShowVersion bool
	GUI         bool
	Foreground  bool
}

// Register adds the common option flags to fs. The caller owns flag.Parse.
func Register(fs *flag.FlagSet, opts *service.Options) *Flags {
	flags := &Flags{}
	opts.LocalOnly = os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1"
	fs.StringVar(&opts.Root, "root", "", "Kindle root path")
	fs.StringVar(&opts.StateDir, "state-dir", "", "state directory override")
	fs.StringVar(&opts.Settings, "settings", "", "weread.lua path override")
	fs.BoolVar(&opts.KeepMount, "keep-mounted", false, "do not unmount Kindle on exit")
	fs.BoolVar(&opts.LocalOnly, "local-only", opts.LocalOnly, "skip WeRead login/network at startup")
	fs.BoolVar(&flags.ShowVersion, "version", false, "print version")
	fs.BoolVar(&flags.GUI, "gui", false, "GUI mode (accepted for compatibility)")
	fs.BoolVar(&flags.Foreground, "foreground", false, "accepted for compatibility")
	return flags
}

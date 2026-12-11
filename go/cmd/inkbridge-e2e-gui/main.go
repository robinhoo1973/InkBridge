//go:build e2e

// Command inkbridge-e2e-gui is a non-shipped GUI test build. It reuses the
// production startup path and adds only a read-only snapshot writer.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/gui"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	versioninfo "github.com/robinhoo1973/InkBridge/go/internal/version"
)

func main() {
	versioninfo.Load()
	var opts service.Options
	var snapshotPath string
	var showVersion bool
	flag.StringVar(&opts.Root, "root", "", "Kindle root path")
	flag.StringVar(&opts.StateDir, "state-dir", "", "state directory override")
	flag.StringVar(&opts.Settings, "settings", "", "weread.lua path override")
	opts.LocalOnly = os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1"
	flag.BoolVar(&opts.KeepMount, "keep-mounted", false, "do not unmount Kindle on exit")
	flag.BoolVar(&opts.LocalOnly, "local-only", opts.LocalOnly, "skip WeRead login/network at startup")
	flag.StringVar(&snapshotPath, "e2e-state", "", "read-only snapshot JSON output path")
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.Parse()
	if showVersion {
		fmt.Println(versioninfo.String())
		return
	}
	os.Exit(gui.RunE2E(opts, snapshotPath))
}

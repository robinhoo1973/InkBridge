//go:build e2e

// Command inkbridge-e2e-gui is a non-shipped GUI test build. It reuses the
// production startup path and adds only a read-only snapshot writer.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/appopts"
	"github.com/robinhoo1973/InkBridge/go/internal/gui"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	versioninfo "github.com/robinhoo1973/InkBridge/go/internal/version"
)

func main() {
	versioninfo.Load()
	var opts service.Options
	var snapshotPath string
	flags := appopts.Register(flag.CommandLine, &opts)
	flag.StringVar(&snapshotPath, "e2e-state", "", "read-only snapshot JSON output path")
	flag.Parse()
	_ = flags.GUI
	_ = flags.Foreground
	if flags.ShowVersion {
		fmt.Println(versioninfo.String())
		return
	}
	os.Exit(gui.RunE2E(opts, snapshotPath))
}

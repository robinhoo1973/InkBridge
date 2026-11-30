// Command inkbridge-gui is the Fyne desktop window. The CLI binary starts it
// (detached by default) so headless CLI/TUI users do not need GL/X11 libraries.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/gui"
	"github.com/robinhoo1973/InkBridge/go/internal/legacy"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	versioninfo "github.com/robinhoo1973/InkBridge/go/internal/version"
)

func main() {
	versioninfo.Load()
	legacy.Cleanup()
	var opts service.Options
	var showVersion, guiFlag, foreground bool
	flag.StringVar(&opts.Root, "root", "", "Kindle root path")
	flag.StringVar(&opts.StateDir, "state-dir", "", "state directory override")
	flag.StringVar(&opts.Settings, "settings", "", "weread.lua path override")
	flag.BoolVar(&opts.KeepMount, "keep-mounted", false, "do not unmount Kindle on exit")
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.BoolVar(&guiFlag, "gui", false, "GUI mode (accepted for compatibility)")
	flag.BoolVar(&foreground, "foreground", false, "accepted for compatibility")
	flag.Parse()
	_ = guiFlag
	_ = foreground
	if showVersion {
		fmt.Println(versioninfo.String())
		return
	}
	os.Exit(gui.Run(opts))
}

// Command inkbridge is the Fyne desktop application.
//
// The checked-in rsrc_windows_*.syso files give the PE binary its Explorer
// icon. Regenerate both after changing assets/inkbridge.ico:
//
//go:generate go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico ../../../assets/inkbridge.ico -o rsrc_windows_amd64.syso
//go:generate go run github.com/akavel/rsrc@v0.10.2 -arch arm64 -ico ../../../assets/inkbridge.ico -o rsrc_windows_arm64.syso
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/gui"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/tlsroots"
	versioninfo "github.com/robinhoo1973/InkBridge/go/internal/version"
)

// installExtraRoots lets a corporate TLS proxy work without changing the
// system trust store. The shared tlsroots pool appends INKBRIDGE_CA_FILE or
// the per-user ca.pem and never disables verification.
func installExtraRoots() {
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		transport.TLSClientConfig = &tls.Config{RootCAs: tlsroots.Pool()}
	}
}

func main() {
	configureSystemProxy()
	versioninfo.Load()
	installExtraRoots()
	var opts service.Options
	var showVersion, guiFlag, foreground bool
	flag.StringVar(&opts.Root, "root", "", "Kindle root path")
	flag.StringVar(&opts.StateDir, "state-dir", "", "state directory override")
	flag.StringVar(&opts.Settings, "settings", "", "weread.lua path override")
	flag.BoolVar(&opts.KeepMount, "keep-mounted", false, "do not unmount Kindle on exit")
	flag.BoolVar(&opts.LocalOnly, "local-only", false, "skip WeRead login/network at startup")
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.BoolVar(&guiFlag, "gui", false, "GUI mode (accepted for compatibility)")
	flag.BoolVar(&foreground, "foreground", false, "accepted for compatibility")
	flag.Parse()
	if os.Getenv("INKBRIDGE_NO_AUTO_LOGIN") == "1" {
		opts.LocalOnly = true
	}
	_ = guiFlag
	_ = foreground
	if showVersion {
		fmt.Println(versioninfo.String())
		return
	}
	os.Exit(gui.Run(opts))
}

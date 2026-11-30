package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/cli"
	"github.com/robinhoo1973/InkBridge/go/internal/legacy"
	versioninfo "github.com/robinhoo1973/InkBridge/go/internal/version"
)

type listFlag []string

func (f *listFlag) String() string { return fmt.Sprint([]string(*f)) }
func (f *listFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

func main() {
	versioninfo.Load()
	legacy.Cleanup()
	var opts cli.Options
	var showVersion, checkDeps, install bool
	var doctor, login, gui, tui, plain, foreground, yes bool
	var download, convert, notes listFlag
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.BoolVar(&opts.List, "list", false, "list books and status")
	flag.Var(&download, "download", "download EPUB: all/missing or ID/title")
	flag.Var(&convert, "convert", "convert and copy: all/pending or ID/title")
	flag.Var(&notes, "notes", "sync Kindle notes: all or ID/title")
	flag.BoolVar(&opts.Upload, "upload", false, "upload notes to WeRead")
	flag.BoolVar(&opts.DryRun, "dry-run", false, "show actions without changing files")
	flag.BoolVar(&opts.KeepMount, "keep-mounted", false, "do not unmount Kindle on exit")
	flag.StringVar(&opts.Root, "root", "", "Kindle root path (skip auto-mount)")
	flag.StringVar(&opts.StateDir, "state-dir", "", "state directory override")
	flag.StringVar(&opts.Settings, "settings", "", "weread.lua settings path override")
	flag.BoolVar(&doctor, "doctor", false, "check environment")
	flag.BoolVar(&login, "login", false, "QR login through weread-omni")
	flag.BoolVar(&checkDeps, "check-deps", false, "check dependencies")
	flag.BoolVar(&install, "install", false, "install missing components")
	flag.BoolVar(&gui, "gui", false, "force GUI")
	flag.BoolVar(&tui, "tui", false, "force TUI")
	flag.BoolVar(&plain, "plain", false, "plain text UI")
	flag.BoolVar(&foreground, "foreground", false, "keep the GUI attached to this terminal")
	flag.BoolVar(&yes, "yes", false, "assume yes")
	flag.Parse()
	_ = yes

	if showVersion {
		fmt.Println(versioninfo.String())
		return
	}
	opts.CheckDeps = checkDeps
	opts.Doctor = doctor
	opts.Login = login
	opts.Install = install
	opts.TUI = tui
	opts.Plain = plain
	opts.Foreground = foreground
	opts.GUI = gui
	if len(download) > 0 {
		opts.Download = download
	}
	if len(convert) > 0 {
		opts.Convert = convert
	}
	if len(notes) > 0 {
		opts.Notes = notes
	}
	os.Exit(cli.Run(opts))
}

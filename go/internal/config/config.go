package config

import (
	"os"
	"path/filepath"
	"runtime"
)

const (
	AppStateName   = "kindle-weread-sync"
	CacheSubdir    = "koreader/weread/cache"
	ClipName       = "My Clippings.txt"
	StateFileName  = "state.json"
	LedgerFileName = "ledger.json"
)

// Paths mirrors the Python module-level paths.
type Paths struct {
	Home      string
	StateDir  string
	StageDir  string
	NotesDir  string
	StateFile string
	Ledger    string
}

func Default() Paths {
	home, _ := os.UserHomeDir()
	stateDir := os.Getenv("INKBRIDGE_STATE_DIR")
	if stateDir == "" {
		switch runtime.GOOS {
		case "windows":
			base := os.Getenv("LOCALAPPDATA")
			if base == "" {
				base = home
			}
			stateDir = filepath.Join(base, AppStateName)
		case "darwin":
			stateDir = filepath.Join(home, "Library", "Application Support", AppStateName)
		default:
			stateDir = filepath.Join(home, ".local", "share", AppStateName)
		}
	}
	return Paths{
		Home: home, StateDir: stateDir,
		StageDir:  filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, StateFileName),
		Ledger:    filepath.Join(stateDir, LedgerFileName),
	}
}

func (p Paths) CacheDir(root string) string {
	return filepath.Join(root, filepath.FromSlash(CacheSubdir))
}

func (p Paths) ClipFile(root string) string {
	return filepath.Join(root, "documents", ClipName)
}

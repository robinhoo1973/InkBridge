//go:build e2e

package gui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSnapshotHasBoundsAndNoBookContent(t *testing.T) {
	u := newTestUI(t)
	snap := captureE2ESnapshot(u)
	if snap.Version == "" || snap.Phase == "" {
		t.Fatalf("incomplete snapshot: %#v", snap)
	}
	if snap.PID != os.Getpid() {
		t.Fatalf("snapshot pid = %d, want %d", snap.PID, os.Getpid())
	}
	if snap.Widgets == nil {
		t.Fatal("nil widget map")
	}
	if _, ok := snap.Widgets["login_chip"]; !ok {
		t.Fatal("login_chip bounds missing")
	}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pid", "seq", "shown", "jobs_busy", "maximized", "minimized", "first_card_hovered"} {
		if _, ok := doc[key]; !ok {
			t.Fatalf("snapshot missing lifecycle field %q", key)
		}
	}
	if pid, ok := doc["pid"].(float64); !ok || int(pid) != os.Getpid() {
		t.Fatalf("snapshot pid = %v, want %d", doc["pid"], os.Getpid())
	}
	// The snapshot must stay an observation surface, not a data dump.
	for _, forbidden := range []string{"title", "author", "ledger", "token", "cookie", "path"} {
		if _, ok := doc[forbidden]; ok {
			t.Fatalf("snapshot exposed forbidden field %q", forbidden)
		}
	}
}

func TestSnapshotWriteIsAtomicAndPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snapshot.json")
	if err := writeE2ESnapshot(path, E2ESnapshot{Version: "test", Phase: "catalog"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("snapshot mode = %o, want private", info.Mode().Perm())
	}
	var got E2ESnapshot
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != "test" || got.Phase != "catalog" {
		t.Fatalf("snapshot = %#v", got)
	}
}

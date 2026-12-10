package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

// Load mirrors the JSON loader: missing or corrupt files return the default.
func Load[T any](path string, def T) T {
	data, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return def
	}
	return value
}

// Save writes JSON atomically, preserving the 2-space indent and
// non-escaped UTF-8 output.
func Save(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	fail := func(err error) error {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		return fail(err)
	}
	if _, err := tmpFile.Write(buf.Bytes()); err != nil {
		return fail(err)
	}
	if err := tmpFile.Sync(); err != nil {
		return fail(err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Best-effort directory fsync: the rename above has already published the
	// new file atomically, and some FUSE/CIFS mounts reject fsync on a
	// directory (EINVAL/ENOTSUP) or cannot open it at all. Reporting those as
	// a failed save made callers abort work that had actually succeeded.
	if dirFile, err := os.Open(dir); err == nil {
		if runtime.GOOS != "windows" {
			_ = dirFile.Sync()
		}
		_ = dirFile.Close()
	}
	return nil
}

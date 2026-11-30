package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// Load mirrors Python load_json: missing or corrupt files return the default.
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

// Save writes JSON atomically, preserving Python's 2-space indent and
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
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

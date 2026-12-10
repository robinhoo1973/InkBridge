package epub

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
)

// WriteEPUB publishes a built EPUB directory as a ZIP atomically.
func WriteEPUB(tmpDir, outPath string) error {
	// A per-build unique name prevents concurrent builds from truncating each
	// other. The old output remains intact until the ZIP is complete and synced.
	f, err := os.CreateTemp(filepath.Dir(outPath), "."+filepath.Base(outPath)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	zw := zip.NewWriter(f)
	write := func(name string, method uint16) (io.Writer, error) {
		header := &zip.FileHeader{Name: name, Method: method}
		if method == zip.Deflate {
			header.SetMode(0o644)
		}
		return zw.CreateHeader(header)
	}
	mime, _ := os.ReadFile(filepath.Join(tmpDir, "mimetype"))
	w, err := write("mimetype", zip.Store)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := w.Write(mime); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	err = filepath.Walk(tmpDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() || info.Name() == "mimetype" {
			return walkErr
		}
		rel, err := filepath.Rel(tmpDir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := write(filepath.ToSlash(rel), zip.Deflate)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

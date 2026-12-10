package gui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// usbStats is a read-only snapshot of the mounted Kindle volume. All values
// are measured at refresh time; the dialog never treats a previous snapshot
// as current after the mount path changes.
type usbStats struct {
	Root        string
	SampledAt   time.Time
	TotalBytes  uint64
	FreeBytes   uint64
	UsedBytes   uint64
	DocsWeRead  int
	DocsOther   int
	Sidecars    int
	Clippings   bool
	ClippingsSz int64
	ReadOnly    bool
	SpaceErr    error
	ScanErr     error
}

// readUSBStats scans documents/ and the volume's free-space counters. The
// caller passes a detached copy of catalog shelf/cloud paths so this can run
// while a sync worker owns service state. It never reads *model.Book values.
func readUSBStats(ctx context.Context, root string, shelfPaths []string) usbStats {
	stats := usbStats{Root: root, SampledAt: time.Now()}
	space, err := readDiskSpace(root)
	if err != nil {
		stats.SpaceErr = err
	} else {
		stats.TotalBytes = space.Total
		stats.FreeBytes = space.Free
		stats.ReadOnly = space.ReadOnly
		if space.Total >= space.Free {
			stats.UsedBytes = space.Total - space.Free
		}
	}

	docs := filepath.Join(root, "documents")
	weRead := make(map[string]bool, len(shelfPaths))
	for _, path := range shelfPaths {
		if path != "" {
			weRead[normalizeUSBPath(path)] = true
		}
	}

	if err := ctx.Err(); err != nil {
		stats.ScanErr = err
	} else if entries, readErr := os.ReadDir(docs); readErr != nil {
		stats.ScanErr = readErr
	} else {
		for _, entry := range entries {
			if ctx.Err() != nil {
				stats.ScanErr = ctx.Err()
				break
			}
			if entry.IsDir() {
				if strings.EqualFold(filepath.Ext(entry.Name()), ".sdr") {
					stats.Sidecars++
				}
				continue
			}
			// Do not count symlinks, hidden files, or crash leftovers.
			if entry.Type()&os.ModeSymlink != 0 || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			name := entry.Name()
			if strings.EqualFold(name, "My Clippings.txt") {
				if info, statErr := entry.Info(); statErr == nil {
					stats.Clippings = true
					stats.ClippingsSz = info.Size()
				}
				continue
			}
			if !isKindleDocument(name) {
				continue
			}
			if info, statErr := entry.Info(); statErr != nil || info.Size() == 0 {
				// A zero-byte file is not a usable book and must not inflate
				// the library mix.
				continue
			}
			if weRead[normalizeUSBPath(filepath.Join(docs, name))] {
				stats.DocsWeRead++
			} else {
				stats.DocsOther++
			}
		}
	}
	return stats
}

func normalizeUSBPath(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func isKindleDocument(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".azw", ".azw3", ".kfx", ".mobi", ".prc", ".epub", ".pdf", ".txt":
		return true
	default:
		return false
	}
}

func formatBytes(n uint64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/float64(1<<30))
	}
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	}
	return fmt.Sprintf("%d KB", n/1024)
}

func usbSpaceSummary(s usbStats) (used, total, free string) {
	return formatBytes(s.UsedBytes), formatBytes(s.TotalBytes), formatBytes(s.FreeBytes)
}

func usbVolumeLabel(root string) string {
	if root == "" {
		return "未连接"
	}
	root = strings.TrimRight(root, `/\`)
	label := filepath.Base(root)
	// On Windows a drive root such as E:\ trims to "E:", whose Base is a bare
	// separator; show the drive instead of a backslash.
	if label == string(os.PathSeparator) || label == "/" {
		if vol := filepath.VolumeName(root); vol != "" {
			return vol
		}
	}
	return label
}

// usbShelfPaths copies only the path scalars the background scan needs. Do
// not pass *model.Book into the goroutine: the UI mutates Shelf/CloudPath.
func usbShelfPaths(books []*model.Book) []string {
	out := make([]string, 0, len(books))
	for _, b := range books {
		if b == nil {
			continue
		}
		if b.Shelf != "" {
			out = append(out, b.Shelf)
		}
		if b.CloudPath != "" {
			out = append(out, b.CloudPath)
		}
	}
	return out
}

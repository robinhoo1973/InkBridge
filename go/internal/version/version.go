package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Version/Build are overridden by release builds via -ldflags.
var (
	Version = "0.1.0"
	Build   = "0"
)

func String() string {
	if Build != "" && Build != "0" {
		return Version + "-r" + Build
	}
	return Version
}

type buildInfo struct {
	Version string `json:"version"`
	Build   int    `json:"build"`
}

// Load overlays a generated build-info.json and environment overrides while
// keeping the embedded 0.1.0 fallback for a plain clone.
func Load() {
	if data, err := os.ReadFile(find("build-info.json")); err == nil {
		var info buildInfo
		if json.Unmarshal(data, &info) == nil {
			if info.Version != "" {
				Version = info.Version
			}
			if info.Build > 0 {
				Build = strconv.Itoa(info.Build)
			}
		}
	}
	if data, err := os.ReadFile(find("version.txt")); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			Version = v
		}
	}
	if v := strings.TrimSpace(os.Getenv("INKBRIDGE_VERSION")); v != "" {
		Version = v
	}
	if b, err := strconv.Atoi(strings.TrimSpace(os.Getenv("INKBRIDGE_BUILD"))); err == nil && b > 0 {
		Build = strconv.Itoa(b)
	}
}

func find(name string) string {
	candidates := []string{name, filepath.Join(filepath.Dir(os.Args[0]), name)}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, name), filepath.Join(wd, "..", name))
	}
	for _, cand := range candidates {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return name
}

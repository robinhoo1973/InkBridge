//go:build !windows

package deps

import "os"

func isRoot() bool { return os.Geteuid() == 0 }

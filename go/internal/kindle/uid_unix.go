//go:build !windows

package kindle

import "os"

func isRoot() bool { return os.Geteuid() == 0 }
func uid() int     { return os.Getuid() }
func gid() int     { return os.Getgid() }

//go:build windows

package kindle

func isRoot() bool { return false }
func uid() int     { return 0 }
func gid() int     { return 0 }

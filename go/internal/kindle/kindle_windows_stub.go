//go:build !windows

package kindle

// findWindows is implemented in kindle_windows.go. FindPartition keeps a
// runtime.GOOS switch, so the symbol must still exist when compiling for
// Linux or macOS even though that branch is unreachable there.
func findWindows() (Partition, bool) { return Partition{}, false }

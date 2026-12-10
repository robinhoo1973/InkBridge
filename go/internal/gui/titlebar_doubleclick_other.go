//go:build !darwin && !windows

package gui

// Non-macOS/Windows backends recognize double-clicks through the Fyne drag
// surface; only macOS and Windows install native monitors.
func installNativeDoubleClick(func()) {}

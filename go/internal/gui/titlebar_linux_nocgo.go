//go:build linux && !cgo

package gui

func x11Available() bool                { return false }
func stripNativeTitlebar(uintptr) bool  { return false }
func applyWindowsTitleBar(string, bool) {}
func windowMinimize()                   {}
func windowToggleMaximize()             {}
func windowClose()                      {}
func windowStartMove() bool             { return false }
func windowStartResize(int)             {}
func windowResizeBy(int, int, int)      {}
func windowMoveBy(int, int)             {}
func windowIsMaximized() bool           { return false }

func windowBeginDrag()     {}
func windowFollowPointer() {}

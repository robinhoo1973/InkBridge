//go:build !windows && !linux && !darwin

package gui

func applyWindowsTitleBar(string, bool) {}

func x11Available() bool                  { return false }
func stripNativeTitlebarContext(any) bool { return false }
func windowMinimize()                     {}
func windowMinimizeSupported() bool       { return false }
func windowToggleMaximize()               {}
func windowClose()                        {}
func windowStartMove() bool               { return false }
func windowStartResize(int)               {}
func windowResizeBy(int, int, int)        {}
func windowIsMaximized() bool             { return false }
func windowIsMinimized() bool             { return false }
func windowIsVisible() bool               { return true }

func windowBeginDrag()     {}
func windowFollowPointer() {}

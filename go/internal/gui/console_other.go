//go:build !windows

package gui

import "os/exec"

// hideConsole is a no-op outside Windows, where child helpers never allocate
// a console window.
func hideConsole(cmd *exec.Cmd) *exec.Cmd { return cmd }

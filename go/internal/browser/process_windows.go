//go:build windows

package browser

import (
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// configureProcessGroup is a no-op on Windows; taskkill /T walks the tree.
func configureProcessGroup(cmd *exec.Cmd) {}

// killProcessTree terminates the browser and its child processes.
func killProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	// The GUI has no console of its own, so a bare taskkill would flash one.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	return cmd.Run()
}

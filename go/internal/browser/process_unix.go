//go:build !windows

package browser

import (
	"errors"
	"os/exec"
	"syscall"
)

// configureProcessGroup makes the browser its own process-group leader, so
// renderer/GPU children share a group that can be terminated in one call.
func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessTree kills the browser and every child in its process group.
func killProcessTree(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	return nil
}

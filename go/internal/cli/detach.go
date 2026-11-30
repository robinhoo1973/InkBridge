package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/mattn/go-isatty"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/deps"
)

func isTerminal() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd()) ||
		isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

func guiHelper() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	name := "inkbridge-gui"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(filepath.Dir(exe), name)
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return "", fmt.Errorf("未找到 GUI 组件 %s；请使用 release 包或同时构建 ./cmd/inkbridge-gui", path)
	}
	return path, nil
}

// launchGUI starts the separate GUI helper. Keeping Fyne out of the CLI binary
// lets --list/--tui and the release CLI run on systems without GL/X11.
func launchGUI(opts Options, paths config.Paths) int {
	if isTerminal() && missingDeps(paths) {
		fmt.Println("启动前安装缺失组件（首次可能较慢）…")
		if err := deps.Install(paths); err != nil {
			fmt.Fprintln(os.Stderr, "组件安装未完成:", err)
		}
	}
	if isTerminal() && deps.GUIRuntimeMissing() {
		fmt.Println("安装图形界面运行库…")
		if err := deps.InstallGUIRuntime(); err != nil {
			fmt.Fprintln(os.Stderr, "图形运行库安装未完成（可继续使用 TUI）:", err)
		}
	}
	helper, err := guiHelper()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	args := make([]string, 0, 8)
	if opts.Root != "" {
		args = append(args, "--root", opts.Root)
	}
	if opts.StateDir != "" {
		args = append(args, "--state-dir", opts.StateDir)
	}
	if opts.Settings != "" {
		args = append(args, "--settings", opts.Settings)
	}
	if opts.KeepMount {
		args = append(args, "--keep-mounted")
	}
	cmd := exec.Command(helper, args...)
	if opts.Foreground || !isTerminal() {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			if exit, ok := err.(*exec.ExitError); ok {
				return exit.ExitCode()
			}
			return 1
		}
		return 0
	}
	if err := os.MkdirAll(paths.StateDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	logPath := filepath.Join(paths.StateDir, "inkbridge-gui.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = log, log
	configureDetach(cmd)
	if err := cmd.Start(); err != nil {
		log.Close()
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = log.Close()
	fmt.Printf("GUI 已在后台启动。日志: %s\n", logPath)
	return 0
}

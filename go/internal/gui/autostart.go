package gui

import (
	"fmt"
	"os"
	"path/filepath"
)

// autostartExecutable returns the absolute path a login item must launch.
func autostartExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位程序路径：%w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return "", fmt.Errorf("解析程序路径：%w", err)
	}
	return exe, nil
}

// writeAutostartFile replaces the login item atomically so a failed write
// never leaves a truncated file that autostartEnabled would report as enabled.
func writeAutostartFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建自启动目录：%w", err)
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("写入自启动配置：%w", err)
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o644); err != nil {
		cleanup()
		return fmt.Errorf("写入自启动配置：%w", err)
	}
	if _, err := f.WriteString(content); err != nil {
		cleanup()
		return fmt.Errorf("写入自启动配置：%w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写入自启动配置：%w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写入自启动配置：%w", err)
	}
	return nil
}

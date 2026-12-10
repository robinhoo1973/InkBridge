//go:build windows

package gui

import (
	"fmt"

	"golang.org/x/sys/windows/registry"
)

const (
	autostartRunKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartRunName = "InkBridge"
)

func autostartEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetStringValue(autostartRunName)
	return err == nil && value != ""
}

func setAutostart(enabled bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开启动项注册表：%w", err)
	}
	defer key.Close()
	if !enabled {
		if err := key.DeleteValue(autostartRunName); err != nil && err != registry.ErrNotExist {
			return fmt.Errorf("删除启动项：%w", err)
		}
		return nil
	}
	exe, err := autostartExecutable()
	if err != nil {
		return err
	}
	if err := key.SetStringValue(autostartRunName, `"`+exe+`"`); err != nil {
		return fmt.Errorf("写入启动项：%w", err)
	}
	return nil
}

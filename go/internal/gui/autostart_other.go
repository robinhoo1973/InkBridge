//go:build !windows && !linux && !darwin

package gui

import "errors"

func autostartEnabled() bool { return false }

func setAutostart(bool) error {
	return errors.New("当前平台不支持开机自启动")
}

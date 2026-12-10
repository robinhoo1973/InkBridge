package gui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

const healthProbeInterval = 30 * time.Second

// storageHealth is the last asynchronous storage probe. CacheHealth covers
// the SQLite note cache; StateDirErr covers a read-only/locked state directory
// (the Windows failure that made note counts silently fall back to zero).
type storageHealth struct {
	CacheErr    error
	StateDirErr error
}

func (h storageHealth) empty() bool {
	return h.CacheErr == nil && h.StateDirErr == nil
}

func (h storageHealth) key() string {
	return fmt.Sprintf("%v|%v", h.CacheErr, h.StateDirErr)
}

func booksHaveUnknownCounts(books []*model.Book) bool {
	for _, b := range books {
		if !noteCountsKnown(b) {
			return true
		}
	}
	return false
}

func (u *ui) checkStorageHealth() {
	if u == nil || u.svc == nil || u.healthBtn == nil {
		return
	}
	if !u.healthChecking.CompareAndSwap(false, true) {
		return
	}
	now := time.Now()
	if next := u.healthNextProbe.Load(); next != 0 && now.UnixNano() < next {
		u.healthChecking.Store(false)
		return
	}
	u.healthNextProbe.Store(now.Add(healthProbeInterval).UnixNano())
	stateDir := u.svc.Paths.StateDir
	go func() {
		defer u.healthChecking.Store(false)
		// Probe the cheap local directory first; if it is locked/read-only,
		// the SQLite open is likely to fail for the same reason.
		stateErr := probeWritableDir(stateDir)
		cacheErr := u.svc.CacheHealth()
		fyne.Do(func() {
			if u.isClosed() {
				return
			}
			health := storageHealth{CacheErr: cacheErr, StateDirErr: stateErr}
			key := health.key()
			if key == u.healthKey {
				return
			}
			u.healthKey = key
			u.health = health
			if health.empty() {
				u.healthBtn.Hide()
				u.healthBtn.Refresh()
				if u.chromeTop != nil {
					u.chromeTop.Refresh()
				}
				return
			}
			label := "状态目录只读"
			if health.CacheErr != nil {
				label = "缓存不可用"
			}
			u.healthBtn.SetText(label)
			u.healthBtn.Show()
			u.healthBtn.Refresh()
			// The toolbar was laid out while this button was hidden/zero-sized;
			// without a parent reflow it can stay invisible until a resize.
			if u.chromeTop != nil {
				u.chromeTop.Refresh()
			}
		})
	}()
}

// probeWritableDir writes one hidden probe file. os.Stat permissions are not
// enough on Windows (ACLs) or on a read-only mount, so the only reliable check
// is an actual create+write+remove.
func probeWritableDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("状态目录为空")
	}
	f, err := os.CreateTemp(dir, ".inkbridge-health-*")
	if err != nil {
		return fmt.Errorf("状态目录不可写：%w", err)
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.Write([]byte("ok")); err != nil {
		f.Close()
		return fmt.Errorf("状态目录写入失败：%w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("状态目录写入失败：%w", err)
	}
	return nil
}

func (u *ui) showStorageHealth() {
	health := u.health
	var lines []string
	if health.StateDirErr != nil {
		lines = append(lines, health.StateDirErr.Error())
	}
	if health.CacheErr != nil {
		lines = append(lines, "笔记缓存不可用："+health.CacheErr.Error())
	}
	if len(lines) == 0 {
		lines = append(lines, "当前未检测到存储问题。")
	}
	msg := strings.Join(lines, "\n\n") +
		"\n\n状态目录：" + u.svc.Paths.StateDir +
		"\n\n请检查目录权限、磁盘空间，或安全软件是否阻止写入。"
	showErrorDialog(fmt.Errorf("%s", msg), u.win)
}

func (u *ui) initStorageHealth() {
	u.healthBtn = newActionButton("状态目录只读", theme.WarningIcon(), u.showStorageHealth)
	u.healthBtn.Importance = widget.WarningImportance
	u.healthBtn.Hide()
}

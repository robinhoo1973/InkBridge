package kindle

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const Label = "Kindle"

// isKindleVolumeLabel matches the volume labels the app has always accepted.
// Windows previously expressed this pattern as WMI's -like '*Kindle*'.
func isKindleVolumeLabel(label string) bool {
	return strings.Contains(strings.ToLower(label), "kindle")
}

// kindleDriveFromMask walks the logical-drive bitmask returned by Windows.
// label reports a drive's volume label; ok is false for drives that should be
// skipped (no root, remote, unreadable). Keeping the walk here makes the
// platform policy testable on every OS.
func kindleDriveFromMask(mask uint32, label func(letter byte) (string, bool)) (string, bool) {
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := byte('A' + i)
		name, ok := label(letter)
		if ok && isKindleVolumeLabel(name) {
			return string(rune(letter)) + `:\`, true
		}
	}
	return "", false
}

// Partition is a Kindle USB volume.
type Partition struct {
	Dev   string
	Mount string
}

// FindPartition mirrors find_kindle_partition.
func FindPartition() (Partition, bool) {
	switch runtime.GOOS {
	case "windows":
		return findWindows()
	case "darwin":
		entries, _ := os.ReadDir("/Volumes")
		for _, entry := range entries {
			if !strings.Contains(strings.ToLower(entry.Name()), "kindle") {
				continue
			}
			root := filepath.Join("/Volumes", entry.Name())
			if info, err := os.Stat(filepath.Join(root, "documents")); err == nil && info.IsDir() {
				return Partition{Mount: root}, true
			}
		}
		return Partition{}, false
	default:
		return findLinux()
	}
}

type blockDevice struct {
	Name        string        `json:"name"`
	Label       any           `json:"label"`
	Mountpoint  any           `json:"mountpoint"`
	Mountpoints any           `json:"mountpoints"`
	Children    []blockDevice `json:"children"`
}

func findLinux() (Partition, bool) {
	if out, err := exec.Command("lsblk", "-J", "-o", "NAME,LABEL,TYPE,MOUNTPOINT").Output(); err == nil {
		if part, ok := parseLsblk(out); ok {
			return part, true
		}
	}
	user := os.Getenv("USER")
	home, _ := os.UserHomeDir()
	if user == "" {
		user = filepath.Base(home)
	}
	for _, dir := range []string{
		filepath.Join("/media", user, Label),
		filepath.Join("/run/media", user, Label),
	} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return Partition{Mount: dir}, true
		}
	}
	return Partition{}, false
}

func parseLsblk(data []byte) (Partition, bool) {
	var doc struct {
		Blockdevices []blockDevice `json:"blockdevices"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return Partition{}, false
	}
	var walk func([]blockDevice) (Partition, bool)
	walk = func(devices []blockDevice) (Partition, bool) {
		for _, d := range devices {
			if strings.TrimSpace(fmt.Sprint(d.Label)) == Label {
				mount := mountValue(d.Mountpoint)
				if mount == "" {
					mount = mountValue(d.Mountpoints)
				}
				return Partition{Dev: "/dev/" + d.Name, Mount: mount}, true
			}
			if part, ok := walk(d.Children); ok {
				return part, true
			}
		}
		return Partition{}, false
	}
	return walk(doc.Blockdevices)
}

func mountValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// EnsureMounted mirrors ensure_mounted: returns the root and whether this
// process mounted it.
func EnsureMounted() (string, bool, error) {
	part, ok := FindPartition()
	if !ok {
		msg := "未找到标签为 Kindle 的分区。请连接 Kindle 并解锁/退出 USB 模式"
		if runtime.GOOS == "windows" {
			msg += "\nWindows 需要出现盘符且卷标包含 Kindle；仅显示为 MTP 便携设备时无法写入。"
		}
		return "", false, fmt.Errorf("%s", msg)
	}
	if part.Mount != "" {
		root := part.Mount
		if runtime.GOOS == "windows" {
			if info, err := os.Stat(filepath.Join(root, "documents")); err != nil || !info.IsDir() {
				return "", false, fmt.Errorf("未找到 Kindle documents 目录: %s", filepath.Join(root, "documents"))
			}
			return root, false, nil
		}
		probe := filepath.Join(root, "documents")
		if info, err := os.Stat(probe); err != nil || !info.IsDir() {
			return "", false, fmt.Errorf("未找到 Kindle documents 目录: %s", probe)
		}
		if writable(probe) {
			return root, false, nil
		}
		if info, err := os.Stat(probe); err != nil || !info.IsDir() {
			if writable(root) {
				return root, false, nil
			}
		}
		if runtime.GOOS == "darwin" {
			return "", false, fmt.Errorf("无法写入 %s。请在 Finder 中确认 Kindle 以读写方式挂载", root)
		}
		_ = runSudo("umount", root)
		if err := runSudo("mount", "-o", "uid="+fmt.Sprint(uid())+",gid="+fmt.Sprint(gid())+",iocharset=utf8", part.Dev, root); err != nil {
			return "", false, fmt.Errorf("挂载点不可写且重挂载失败: %s: %w", root, err)
		}
		return root, true, nil
	}
	if runtime.GOOS == "darwin" {
		return "", false, fmt.Errorf("Kindle 卷尚未挂载，请在 Finder 中挂载 /Volumes/Kindle")
	}
	user := os.Getenv("USER")
	home, _ := os.UserHomeDir()
	if user == "" {
		user = filepath.Base(home)
	}
	target := filepath.Join("/media", user, Label)
	if err := os.MkdirAll(target, 0o755); err != nil {
		_ = runSudo("mkdir", "-p", target)
	}
	if err := runSudo("mount", "-o", "uid="+fmt.Sprint(uid())+",gid="+fmt.Sprint(gid())+",iocharset=utf8", part.Dev, target); err != nil {
		return "", false, fmt.Errorf("挂载 %s 失败: %w", part.Dev, err)
	}
	return target, true, nil
}

// EnsureWritable repairs an explicitly supplied root that was mounted by a
// file manager or sudo without uid/gid mapping. Such vfat mounts look present
// but every delete/sync fails with EACCES. Only the actual Kindle mount is
// touched; a custom test/cache directory is left alone.
func EnsureWritable(root string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	probe := filepath.Join(root, "documents")
	if writable(probe) {
		return nil
	}
	if info, err := os.Stat(probe); err != nil || !info.IsDir() {
		return nil
	}
	part, ok := FindPartition()
	if !ok || filepath.Clean(part.Mount) != filepath.Clean(root) || part.Dev == "" {
		return nil
	}
	if err := runSudo("umount", root); err != nil {
		return fmt.Errorf("Kindle 挂载点不可写，卸载失败: %w", err)
	}
	if err := runSudo("mount", "-o", "uid="+fmt.Sprint(uid())+",gid="+fmt.Sprint(gid())+",iocharset=utf8", part.Dev, root); err != nil {
		return fmt.Errorf("Kindle 挂载点不可写，重挂载失败: %w", err)
	}
	if !writable(probe) {
		return fmt.Errorf("Kindle 挂载点仍不可写: %s", root)
	}
	return nil
}

// Unmount mirrors unmount, best effort.
func Unmount(root string) {
	switch runtime.GOOS {
	case "windows":
		fmt.Println("Windows 请使用「安全删除硬件」弹出 Kindle。")
	case "darwin":
		if err := exec.Command("diskutil", "unmount", root).Run(); err == nil {
			fmt.Printf("已卸载 %s，可安全拔线。\n", root)
		}
	default:
		_ = exec.Command("sync").Run()
		if err := runSudo("umount", root); err == nil {
			fmt.Printf("已卸载 %s，可安全拔线。\n", root)
		}
	}
}

func writable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	f, err := os.CreateTemp(path, ".inkbridge-write-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return true
}

func runSudo(args ...string) error {
	if isRoot() {
		cmd := exec.Command(args[0], args[1:]...)
		return cmd.Run()
	}
	// Background mount polling must never block on an interactive password
	// prompt. Non-interactive sudo either succeeds or returns; the user can
	// mount manually if the system requires a password.
	cmd := exec.Command("sudo", append([]string{"-n"}, args...)...)
	return cmd.Run()
}

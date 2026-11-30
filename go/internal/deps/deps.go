package deps

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/omni"
)

const (
	NodeMin    = "22.13.0"
	NodeTarget = "22.23.5"
)

type Status struct {
	Key    string
	Label  string
	OK     bool
	Detail string
}

func Statuses(paths config.Paths) []Status {
	node, nodeVer := FindNode(paths)
	nodeDetail := "缺失"
	if node != "" {
		nodeDetail = node + " " + nodeVer
	}
	omniPath := omni.Find(paths.StateDir)
	omniOK := omni.Healthy(paths.StateDir)
	calibre := convert.FindEbookConvert()
	calibreDetail := calibre
	if calibreDetail == "" {
		calibreDetail = "缺失"
	}
	omniDetail := omniPath
	if omniDetail == "" {
		omniDetail = "缺失"
	} else if !omniOK {
		omniDetail += "（无法运行，需重装）"
	}
	return []Status{
		{"calibre", "Calibre ebook-convert", calibre != "", calibreDetail},
		{"node", "Node >= 22.13", node != "", nodeDetail},
		{"omni", "weread-omni", omniOK, omniDetail},
	}
}

func Install(paths config.Paths) error {
	for _, s := range Statuses(paths) {
		if s.OK {
			continue
		}
		var err error
		switch s.Key {
		case "calibre":
			err = InstallCalibre()
		case "node":
			err = InstallNode(paths)
		case "omni":
			err = InstallOmni(paths)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", s.Label, err)
		}
	}
	return nil
}

func InstallCalibre() error {
	switch runtime.GOOS {
	case "windows":
		return run("winget", "install", "-e", "--id", "calibre.calibre",
			"--accept-package-agreements", "--accept-source-agreements")
	case "darwin":
		brew, err := exec.LookPath("brew")
		if err != nil {
			return fmt.Errorf("未找到 Homebrew")
		}
		return run(brew, "install", "--cask", "calibre")
	default:
		mgr := ""
		for _, name := range []string{"apt-get", "dnf", "yum", "pacman", "zypper", "apk"} {
			if _, err := exec.LookPath(name); err == nil {
				mgr = name
				break
			}
		}
		if mgr == "" {
			return fmt.Errorf("未识别 Linux 包管理器")
		}
		if mgr == "apt-get" {
			_ = sudo("apt-get", "update")
			return sudo("apt-get", "install", "-y", "calibre")
		}
		switch mgr {
		case "dnf", "yum":
			return sudo(mgr, "install", "-y", "calibre")
		case "pacman":
			return sudo("pacman", "-S", "--needed", "--noconfirm", "calibre")
		case "zypper":
			return sudo("zypper", "--non-interactive", "install", "calibre")
		default:
			return sudo("apk", "add", "calibre")
		}
	}
}

// FindNode returns a Node executable and version if >= NodeMin.
func FindNode(paths config.Paths) (string, string) {
	candidates := []string{}
	if p, err := exec.LookPath("node"); err == nil {
		candidates = append(candidates, p)
	}
	candidates = append(candidates,
		filepath.Join(paths.StateDir, "node22", "bin", "node"),
		filepath.Join(paths.StateDir, "node22", "node.exe"),
	)
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() {
			continue
		}
		out, err := exec.Command(cand, "-v").Output()
		if err != nil {
			continue
		}
		ver := strings.TrimSpace(string(out))
		if versionAtLeast(ver, NodeMin) {
			return cand, ver
		}
	}
	return "", ""
}

func InstallNode(paths config.Paths) error {
	dest := filepath.Join(paths.StateDir, "node22")
	platform := "linux"
	switch runtime.GOOS {
	case "windows":
		platform = "win"
	case "darwin":
		platform = "darwin"
	}
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	ext := "tar.gz"
	if platform == "win" {
		ext = "zip"
	}
	name := fmt.Sprintf("node-v%s-%s-%s.%s", NodeTarget, platform, arch, ext)
	url := "https://cdn.npmmirror.com/binaries/node/v" + NodeTarget + "/" + name
	archive := filepath.Join(paths.StateDir, "downloads", name)
	if err := os.MkdirAll(filepath.Dir(archive), 0o755); err != nil {
		return err
	}
	if err := download(url, archive); err != nil {
		return err
	}
	tmp := filepath.Join(paths.StateDir, "node22-extract")
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if ext == "zip" {
		if err := extractZip(archive, tmp); err != nil {
			return err
		}
	} else {
		if err := extractTarGz(archive, tmp); err != nil {
			return err
		}
	}
	entries, _ := os.ReadDir(tmp)
	if len(entries) != 1 || !entries[0].IsDir() {
		return fmt.Errorf("Node 压缩包结构异常")
	}
	_ = os.RemoveAll(dest)
	return os.Rename(filepath.Join(tmp, entries[0].Name()), dest)
}

func InstallOmni(paths config.Paths) error {
	prefix := filepath.Join(paths.StateDir, "node22")
	// Remove a corrupt package/symlink before reinstalling; the Python
	// installer hit a case where the npm bin link pointed at the wrapper.
	_ = os.RemoveAll(filepath.Join(prefix, "node_modules", "weread-omni"))
	for _, name := range []string{
		filepath.Join(prefix, "bin", "weread-omni"),
		filepath.Join(prefix, "weread-omni"),
		filepath.Join(prefix, "weread-omni.cmd"),
	} {
		_ = os.Remove(name)
	}
	node, _ := FindNode(paths)
	if node == "" {
		if err := InstallNode(paths); err != nil {
			return err
		}
		node, _ = FindNode(paths)
	}
	if node == "" {
		return fmt.Errorf("Node 安装后仍不可用")
	}
	npm, err := findNpm(node)
	if err != nil {
		return err
	}
	env := append(os.Environ(), "PATH="+filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := []string{"install", "-g", "--prefix", prefix,
		"--registry=https://registry.npmmirror.com", "weread-omni"}
	if strings.HasSuffix(strings.ToLower(npm), ".js") {
		return runEnv(env, node, append([]string{npm}, args...)...)
	}
	if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(npm), ".cmd") {
		return runEnv(env, "cmd", append([]string{"/c", npm}, args...)...)
	}
	return runEnv(env, npm, args...)
}

func findNpm(node string) (string, error) {
	dir := filepath.Dir(node)
	names := []string{"npm"}
	if runtime.GOOS == "windows" {
		names = []string{"npm.cmd", "npm.exe", "npm"}
	}
	for _, name := range names {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	for _, cand := range []string{
		filepath.Join(dir, "lib", "node_modules", "npm", "bin", "npm-cli.js"),
		filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js"),
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	if p, err := exec.LookPath("npm"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("找不到 npm")
}

func download(rawURL, path string) error {
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

func extractTarGz(path, dest string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, hdr.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("压缩包路径越界: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		}
	}
}

func extractZip(path, dest string) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		target := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("压缩包路径越界: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode()&0o777)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func versionAtLeast(got, min string) bool {
	parse := func(s string) []int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		parts := strings.Split(s, ".")
		out := make([]int, 0, 3)
		for i := 0; i < 3 && i < len(parts); i++ {
			n, _ := strconv.Atoi(strings.TrimFunc(parts[i], func(r rune) bool { return r < '0' || r > '9' }))
			out = append(out, n)
		}
		for len(out) < 3 {
			out = append(out, 0)
		}
		return out
	}
	a, b := parse(got), parse(min)
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return true
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func runEnv(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func sudo(name string, args ...string) error {
	if isRoot() {
		return run(name, args...)
	}
	if err := run("sudo", append([]string{"-n", name}, args...)...); err == nil {
		return nil
	}
	return run("sudo", append([]string{name}, args...)...)
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// GUIRuntimeMissing reports whether the Linux GUI helper lacks its shared
// libraries. Non-Linux platforms always return false.
func GUIRuntimeMissing() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	out, err := exec.Command("ldconfig", "-p").Output()
	if err != nil {
		return false
	}
	text := string(out)
	for _, lib := range []string{"libGL.so.1", "libX11.so.6", "libwayland-client.so.0", "libxkbcommon.so.0"} {
		if !strings.Contains(text, lib) {
			return true
		}
	}
	return false
}

// InstallGUIRuntime installs the Linux desktop runtime libraries used by the
// separate inkbridge-gui helper. It is best effort and never touches Windows
// or macOS.
func InstallGUIRuntime() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	mgr := ""
	for _, name := range []string{"apt-get", "dnf", "yum", "pacman", "zypper", "apk"} {
		if _, err := exec.LookPath(name); err == nil {
			mgr = name
			break
		}
	}
	if mgr == "" {
		return fmt.Errorf("未识别 Linux 包管理器")
	}
	pkgs := map[string][]string{
		"apt-get": {"libgl1", "libx11-6", "libwayland-client0", "libxkbcommon0"},
		"dnf":     {"mesa-libGL", "libX11", "wayland-client", "libxkbcommon"},
		"yum":     {"mesa-libGL", "libX11", "wayland-client", "libxkbcommon"},
		"pacman":  {"mesa", "libx11", "wayland", "libxkbcommon"},
		"zypper":  {"Mesa-libGL1", "libX11-6", "libwayland-client0", "libxkbcommon0"},
		"apk":     {"mesa-gl", "libx11", "wayland", "libxkbcommon"},
	}[mgr]
	args := append([]string{"install"}, pkgs...)
	switch mgr {
	case "apt-get":
		_ = sudo("apt-get", "update")
		return sudo("apt-get", append([]string{"-y"}, args...)...)
	case "dnf", "yum":
		return sudo(mgr, append([]string{"-y"}, args...)...)
	case "pacman":
		return sudo("pacman", append([]string{"-S", "--needed", "--noconfirm"}, pkgs...)...)
	case "zypper":
		return sudo("zypper", append([]string{"--non-interactive", "install"}, pkgs...)...)
	default:
		return sudo("apk", append([]string{"add"}, pkgs...)...)
	}
}

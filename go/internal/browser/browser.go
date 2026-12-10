// Package browser launches a temporary Chromium-based browser with a local
// DevTools endpoint. It lets the GUI watch the Amazon OAuth redirect without
// asking the user to copy a URL and without ever receiving the Amazon
// password, OTP, or cookies.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Session is one temporary browser process and its DevTools endpoint.
type Session struct {
	cmd     *exec.Cmd
	profile string
	port    int
	client  *http.Client
}

// Open launches a temporary browser profile at rawURL. The profile is removed
// by Close; it is intentionally separate from the user's normal browser data.
func Open(ctx context.Context, rawURL string) (*Session, error) {
	bin, err := executable()
	if err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	profile, err := os.MkdirTemp("", "inkbridge-amazon-auth-*")
	if err != nil {
		return nil, err
	}
	args := []string{
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=SigninPromo",
		"--window-size=920,760",
		"--app=" + rawURL,
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	// Put Chromium in its own process group on Unix so Close can kill
	// renderer/GPU children; Windows uses taskkill /T in the platform helper.
	configureProcessGroup(cmd)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(profile)
		return nil, fmt.Errorf("启动浏览器失败: %w", err)
	}
	return &Session{
		cmd: cmd, profile: profile, port: port,
		client: &http.Client{Timeout: 1500 * time.Millisecond},
	}, nil
}

// WaitForURL polls the DevTools target list until the page URL satisfies
// match. It never inspects page contents or credentials.
func (s *Session) WaitForURL(ctx context.Context, match func(string) bool) (string, error) {
	if s == nil {
		return "", fmt.Errorf("浏览器会话未启动")
	}
	deadline := time.NewTimer(10 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline.C:
			return "", fmt.Errorf("等待 Amazon 登录超时")
		case <-ticker.C:
			for _, target := range s.targets(ctx) {
				if match != nil && !match(target.URL) {
					continue
				}
				if strings.Contains(target.URL, "authorization_code=") {
					return target.URL, nil
				}
			}
		}
	}
}

type devTarget struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

func (s *Session) targets(ctx context.Context) []devTarget {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d/json/list", s.port), nil)
	if err != nil {
		return nil
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var targets []devTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil
	}
	return targets
}

// Close stops the temporary browser and removes its profile. It is safe to
// call more than once. It returns the first cleanup failure so a caller can
// tell the user that browser credentials/profile may remain on disk.
func (s *Session) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.cmd != nil {
		if proc := s.cmd.Process; proc != nil {
			// Kill the browser tree first: Chrome spawns renderer/GPU
			// children that keep profile files open. A failure here (notably
			// taskkill on Windows when the browser already exited) is not
			// proof that the profile leaked; proc.Kill and RemoveAll below
			// decide whether cleanup actually failed.
			_ = killProcessTree(proc.Pid)
			if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				if firstErr == nil {
					firstErr = err
				}
			}
			// Always reap the child; ignore the expected signal exit status.
			_ = s.cmd.Wait()
		}
		s.cmd = nil
	}
	if s.profile != "" {
		profile := s.profile
		s.profile = ""
		var removeErr error
		for i := 0; i < 20; i++ {
			if removeErr = os.RemoveAll(profile); removeErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if removeErr != nil {
			if firstErr != nil {
				firstErr = errors.Join(firstErr, fmt.Errorf("清理浏览器临时目录失败: %w", removeErr))
			} else {
				firstErr = fmt.Errorf("清理浏览器临时目录失败: %w", removeErr)
			}
		}
	}
	return firstErr
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func executable() (string, error) {
	if override := strings.TrimSpace(os.Getenv("INKBRIDGE_BROWSER")); override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("INKBRIDGE_BROWSER 不存在: %s", override)
	}
	for _, name := range browserNames() {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	for _, path := range browserPaths() {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("未找到 Chrome/Chromium/Edge，无法自动完成 Amazon 登录")
}

func browserNames() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"chrome.exe", "msedge.exe", "brave.exe"}
	case "darwin":
		return []string{"Google Chrome", "Chromium", "Microsoft Edge"}
	default:
		return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"}
	}
}

func browserPaths() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			out = append(out,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
			)
		}
		return out
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		return []string{"/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"}
	}
}

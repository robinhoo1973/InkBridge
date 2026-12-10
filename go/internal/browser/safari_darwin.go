//go:build darwin

package browser

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// SafariSession is the fallback for Macs without Chrome/Chromium/Edge. Safari
// has no DevTools endpoint, so the front document's URL is read through
// AppleScript. That requires the user to allow Automation access once; the
// returned URL is only used for the Amazon authorization code and is never
// logged.
type SafariSession struct {
	mu          sync.Mutex
	baseline    map[string]bool
	baselineSet bool
	authURL     string
	ready       chan struct{}
	openErr     error
}

// SafariAvailable reports whether Safari is installed. Safari is present on
// every supported macOS install, but keep the check explicit so callers can
// fall back to the manual paste path on unusual images.
func SafariAvailable() bool {
	for _, path := range []string{
		"/Applications/Safari.app",
		"/System/Applications/Safari.app",
		"/System/Cryptexes/App/System/Applications/Safari.app",
	} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// OpenSafari opens the authorization page in the user's normal Safari and
// returns a pollable session. It does not use a temporary profile: Safari has
// no profile-isolation flag, so the user's existing Amazon session is used.
func OpenSafari(ctx context.Context, rawURL string) (*SafariSession, error) {
	if !SafariAvailable() {
		return nil, fmt.Errorf("未找到 Safari")
	}
	sess := &SafariSession{ready: make(chan struct{})}
	// Snapshot the tabs before navigating, but do it off the Fyne goroutine:
	// the first AppleScript read may block on the Automation prompt. Then open
	// the authorization URL and unblock WaitForURL.
	go func() {
		defer close(sess.ready)
		if err := ctx.Err(); err != nil {
			sess.mu.Lock()
			sess.openErr = err
			sess.mu.Unlock()
			return
		}
		if safariRunning() {
			urls, err := safariAuthURLs(ctx)
			if err == nil {
				sess.baseline = urlSet(urls)
				sess.baselineSet = true
			}
		} else {
			sess.baseline = map[string]bool{}
			sess.baselineSet = true
		}
		var lastErr error
		for _, args := range [][]string{
			{"-b", "com.apple.Safari", rawURL},
			{"-a", "Safari", rawURL},
		} {
			cmd := exec.CommandContext(ctx, "open", args...)
			if err := cmd.Run(); err == nil {
				return
			} else {
				lastErr = err
			}
		}
		sess.mu.Lock()
		sess.openErr = lastErr
		sess.mu.Unlock()
	}()
	return sess, nil
}

// WaitForURL polls Safari's front document URL until match accepts it. The
// first read can block on macOS's Automation permission prompt, so the poll
// runs in the caller's goroutine and respects ctx.

// ReadSafariAuthURL reads the current Safari tabs once. The cloud dialog uses
// it for the explicit "从 Safari 读取" recovery action.
func ReadSafariAuthURL(ctx context.Context) (string, error) {
	return safariAuthURL(ctx)
}

func (s *SafariSession) WaitForURL(ctx context.Context, match func(string) bool) (string, error) {
	if s == nil {
		return "", fmt.Errorf("Safari 会话未启动")
	}
	if s.ready != nil {
		select {
		case <-s.ready:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	s.mu.Lock()
	openErr := s.openErr
	s.mu.Unlock()
	if openErr != nil {
		return "", fmt.Errorf("启动 Safari 失败: %w", openErr)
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
			urls, err := safariAuthURLs(ctx)
			if err != nil {
				return "", err
			}
			s.mu.Lock()
			if !s.baselineSet {
				// Ignore tabs that already had a code before this login started;
				// otherwise a stale code from an earlier attempt is exchanged.
				s.baseline = urlSet(urls)
				s.baselineSet = true
				s.mu.Unlock()
				continue
			}
			baseline := s.baseline
			s.mu.Unlock()
			for _, raw := range urls {
				if baseline[raw] {
					continue
				}
				if match != nil && !match(raw) {
					continue
				}
				if strings.Contains(raw, "openid.oa2.authorization_code=") {
					s.mu.Lock()
					s.authURL = raw
					s.mu.Unlock()
					return raw, nil
				}
			}
		}
	}
}

func safariRunning() bool {
	return exec.Command("pgrep", "-x", "Safari").Run() == nil
}

func urlSet(urls []string) map[string]bool {
	set := make(map[string]bool, len(urls))
	for _, u := range urls {
		set[u] = true
	}
	return set
}

func safariAuthURL(ctx context.Context) (string, error) {
	urls, err := safariAuthURLs(ctx)
	if err != nil {
		return "", err
	}
	if len(urls) == 0 {
		return "", nil
	}
	// Safari appends new tabs at the end; the manual "read" action should
	// prefer the newest authorization result over an older stale tab.
	return urls[len(urls)-1], nil
}

// safariAuthURLs returns every Safari tab URL carrying a real Amazon OA2
// authorization code. Amazon may open the result in a new tab or window.
func safariAuthURLs(ctx context.Context) ([]string, error) {
	const script = `tell application "Safari"
set out to ""
repeat with w in windows
repeat with t in tabs of w
set u to URL of t
if u is not missing value and u contains "openid.oa2.authorization_code=" then
if out is "" then
set out to u
else
set out to out & linefeed & u
end if
end if
end repeat
end repeat
return out
end tell`
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := runSafariAppleScript(script)
	if err != nil {
		return nil, fmt.Errorf("读取 Safari 地址失败（请在系统设置中允许 InkBridge 控制 Safari）: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	parts := strings.Split(out, "\n")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			result = append(result, part)
		}
	}
	return result, nil
}

// Close removes the tab that produced the authorization code. Only the exact
// URL captured by WaitForURL is closed, so other Safari tabs/windows the user
// already had open are left alone. A failed login keeps the tab for retry.
func (s *SafariSession) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	authURL := s.authURL
	s.authURL = ""
	s.mu.Unlock()
	if authURL == "" {
		return nil
	}
	script := fmt.Sprintf(`tell application "Safari"
repeat with w in windows
repeat with t in tabs of w
if URL of t is "%s" then
close t
if (count of tabs of w) is 0 then close w
return ""
end if
end repeat
end repeat
return ""
end tell`, strings.ReplaceAll(authURL, `"`, `\"`))
	_, err := runSafariAppleScript(script)
	return err
}

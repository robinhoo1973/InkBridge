// Package cloud wraps Amazon Send to Kindle for InkBridge. It owns the
// long-lived device credential, one-time browser registration, device lookup,
// and delivery of the annotated EPUB. Amazon has no public API for this; the
// protocol work lives in github.com/robinhoo1973/go-sendtokindle.
package cloud

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/go-sendtokindle"

	"github.com/robinhoo1973/InkBridge/go/internal/tlsroots"
)

// Config selects the credential, protocol generation, and target device.
type Config struct {
	CredentialPath string
	Endpoint       sendtokindle.Endpoint
	// Target matches a Kindle serial or name. Empty is rejected: sending to
	// every device would also hit phones and reading apps.
	Target string
}

// Device is the small, UI-safe view of an Amazon owned device.
type Device struct {
	Name   string
	Serial string
}

// DefaultCredentialPath mirrors the sendtokindle CLI so a credential created
// for diagnostics keeps working in InkBridge.
func DefaultCredentialPath() string {
	if p := strings.TrimSpace(os.Getenv("INKBRIDGE_SENDTOKINDLE_CRED")); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "sendtokindle-credential.json"
	}
	return filepath.Join(dir, "sendtokindle", "credential.json")
}

// The Pi's IPv6 route is not reachable while IPv4 is; trying IPv6 first shows
// up as a TLS handshake timeout. Prefer IPv4 and fall back to IPv6 only when
// IPv4 genuinely fails. The longer handshake timeout tolerates slow Amazon
// edge nodes without turning a transient connect delay into a failed upload.
var cloudHTTPClient = &http.Client{
	// A total request budget prevents a stalled upload/download from hanging a
	// sender job forever; 30 minutes covers a 200 MB EPUB on a slow link.
	Timeout: 30 * time.Minute,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dualStackDial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   45 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{RootCAs: tlsroots.Pool()},
	},
}

func dualStackDial(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
		// RFC 6555 happy-eyeballs: a dead IPv6 route costs at most this short
		// delay before the other family is attempted.
		FallbackDelay: 250 * time.Millisecond,
	}
	switch network {
	case "tcp4", "tcp6":
		return dialer.DialContext(ctx, network, addr)
	default:
		// "tcp" (or unset from older callers) lets the dialer race both
		// families instead of the old serial 15-second IPv4 timeout.
		return dialer.DialContext(ctx, "tcp", addr)
	}
}

// Sender is an immutable configuration; credentials are loaded per call so a
// finished authentication is visible without restarting the GUI.
type Sender struct {
	Config Config
}

// New returns a sender with the legacy endpoint, the tested production flow.
func New(cfg Config) *Sender {
	if cfg.CredentialPath == "" {
		cfg.CredentialPath = DefaultCredentialPath()
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = sendtokindle.EndpointLegacy
	}
	return &Sender{Config: cfg}
}

// AccountInfo is the non-secret identity stored in the long-lived credential.
type AccountInfo struct {
	AccountName string
	HomeRegion  string
	Serial      string
}

// Account reads the persisted credential without contacting Amazon.
func (s *Sender) Account() (AccountInfo, error) {
	c, err := s.load()
	if err != nil {
		return AccountInfo{}, err
	}
	return AccountInfo{
		AccountName: c.AccountName(),
		HomeRegion:  c.HomeRegion(),
		Serial:      c.Serial(),
	}, nil
}

// Authorized reports whether a credential file exists and is readable.
func (s *Sender) Authorized() bool {
	if s == nil {
		return false
	}
	info, err := os.Stat(s.Config.CredentialPath)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func (s *Sender) load() (*sendtokindle.Client, error) {
	if s == nil {
		return nil, fmt.Errorf("云端发送未配置")
	}
	f, err := os.Open(s.Config.CredentialPath)
	if err != nil {
		return nil, fmt.Errorf("未授权 Kindle 云端：请先完成 Amazon 登录")
	}
	defer f.Close()
	c, err := sendtokindle.LoadWithOptions(f,
		sendtokindle.WithEndpoint(s.Config.Endpoint),
		sendtokindle.WithHTTPClient(cloudHTTPClient))
	if err != nil {
		return nil, fmt.Errorf("Kindle 云端凭据无效: %w", err)
	}
	return c, nil
}

// Devices lists the account's Kindles and reading apps.
func (s *Sender) Devices(ctx context.Context) ([]Device, error) {
	c, err := s.load()
	if err != nil {
		return nil, err
	}
	owned, err := c.Devices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(owned))
	for _, d := range owned {
		out = append(out, Device{Name: d.Name, Serial: d.Serial})
	}
	return out, nil
}

// SendFile uploads one EPUB with NoArchive so Amazon does not keep a second
// copy in the cloud library. The Kindle still receives the document, but
// removing the downloaded file is final and InkBridge never needs a web
// session or an undocumented delete endpoint.
func (s *Sender) SendFile(ctx context.Context, path, title, author, target string) (string, error) {
	if !s.Authorized() {
		return "", fmt.Errorf("未授权 Kindle 云端：请先完成 Amazon 登录")
	}
	if target == "" {
		return "", fmt.Errorf("未设置 Kindle 设备，无法选择云端投送目标")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() <= 0 {
		return "", fmt.Errorf("EPUB 为空: %s", path)
	}
	c, err := s.load()
	if err != nil {
		return "", err
	}
	owned, err := c.Devices(ctx)
	if err != nil {
		return "", err
	}
	serial, err := matchTarget(owned, target)
	if err != nil {
		return "", err
	}
	sku, err := c.Send(ctx, sendtokindle.Document{
		Content:   f,
		Size:      info.Size(),
		Title:     title,
		Author:    author,
		Format:    "EPUB",
		NoArchive: true,
		Targets:   []string{serial},
	})
	if err != nil {
		return "", err
	}
	return sku, nil
}

func matchTarget(devices []sendtokindle.OwnedDevice, target string) (string, error) {
	target = strings.TrimSpace(target)
	var matches []string
	for _, d := range devices {
		if strings.Contains(d.Serial, target) || strings.Contains(d.Name, target) {
			matches = append(matches, d.Serial)
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("未找到 Kindle 设备 %q", target)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("Kindle 设备 %q 匹配到多台，请填写更完整的序列号", target)
	}
	return matches[0], nil
}

// Auth is one in-flight PKCE registration. Keep it in memory only.
type Auth struct {
	Verifier string
	URL      string
}

// StartAuth creates a PKCE verifier and the Amazon sign-in URL.
func StartAuth() (*Auth, error) {
	verifier, err := sendtokindle.NewVerifier()
	if err != nil {
		return nil, err
	}
	return &Auth{Verifier: verifier, URL: sendtokindle.SignInURL(verifier)}, nil
}

// FinishAuth exchanges the redirected authorization code for a device
// credential and stores it owner-readable only.
func FinishAuth(ctx context.Context, a *Auth, redirect string, cfg Config) error {
	if a == nil || a.Verifier == "" {
		return fmt.Errorf("授权会话已失效，请重新生成登录链接")
	}
	code, err := sendtokindle.AuthorizationCode(redirect)
	if err != nil {
		return err
	}
	if cfg.CredentialPath == "" {
		cfg.CredentialPath = DefaultCredentialPath()
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = sendtokindle.EndpointLegacy
	}
	c, err := sendtokindle.Register(ctx, code, a.Verifier,
		sendtokindle.WithEndpoint(cfg.Endpoint),
		sendtokindle.WithHTTPClient(cloudHTTPClient))
	if err != nil {
		return err
	}
	var buf strings.Builder
	if err := c.Marshal(&buf); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.CredentialPath), 0o700); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(cfg.CredentialPath), ".sendtokindle-*.part")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := tmpFile.WriteString(buf.String()); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// os.Rename replaces an existing credential atomically on Windows too
	// (MoveFileEx with MOVEFILE_REPLACE_EXISTING). Deleting first would lose
	// the only working credential if the rename then failed.
	if err := os.Rename(tmp, cfg.CredentialPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

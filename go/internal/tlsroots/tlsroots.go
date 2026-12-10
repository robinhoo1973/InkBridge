// Package tlsroots builds the process trust pool from the system roots plus an
// optional corporate proxy CA. Keeping one policy avoids the default and
// dedicated HTTP transports trusting different certificate sets.
package tlsroots

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
)

// Pool returns the system pool with INKBRIDGE_CA_FILE and the per-user
// InkBridge/ca.pem appended when present. Certificate verification is never
// disabled; a missing or malformed extra file leaves the system roots alone.
func Pool() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	candidates := make([]string, 0, 2)
	if path := strings.TrimSpace(os.Getenv("INKBRIDGE_CA_FILE")); path != "" {
		candidates = append(candidates, path)
	}
	if dir, err := os.UserConfigDir(); err == nil {
		candidates = append(candidates, filepath.Join(dir, "InkBridge", "ca.pem"))
	}
	for _, path := range candidates {
		pem, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pool.AppendCertsFromPEM(pem)
	}
	return pool
}

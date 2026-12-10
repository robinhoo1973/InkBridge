//go:build !darwin

package browser

import (
	"context"
	"fmt"
)

type SafariSession struct{}

func SafariAvailable() bool { return false }

func OpenSafari(context.Context, string) (*SafariSession, error) {
	return nil, fmt.Errorf("Safari 仅在 macOS 上可用")
}

func ReadSafariAuthURL(context.Context) (string, error) {
	return "", fmt.Errorf("Safari 仅在 macOS 上可用")
}

func (s *SafariSession) WaitForURL(context.Context, func(string) bool) (string, error) {
	return "", fmt.Errorf("Safari 仅在 macOS 上可用")
}

func (s *SafariSession) Close() error { return nil }

//go:build darwin

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/net/http/httpproxy"
)

// configureSystemProxy maps macOS's network proxy settings into the
// HTTP(S)_PROXY variables Go's transports read. A GUI app launched by launchd
// does not inherit the shell environment, so Safari can reach the network
// while Go dials the blocked direct route.
func configureSystemProxy() {
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("https_proxy") != "" {
		return
	}
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return
	}
	values := map[string]string{}
	exceptions := []string{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line == "}" || strings.HasSuffix(line, "{") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if key == "0" || key == "1" || key == "2" || key == "3" || key == "4" {
			exceptions = append(exceptions, value)
			continue
		}
		values[key] = value
	}
	if values["HTTPSEnable"] != "1" && values["HTTPEnable"] != "1" {
		return
	}
	host := values["HTTPSProxy"]
	port := values["HTTPSPort"]
	if host == "" || port == "" {
		host = values["HTTPProxy"]
		port = values["HTTPPort"]
	}
	if host == "" || port == "" {
		return
	}
	if _, err := strconv.Atoi(port); err != nil {
		return
	}
	proxy := fmt.Sprintf("http://%s:%s", host, port)
	_ = os.Setenv("HTTPS_PROXY", proxy)
	_ = os.Setenv("HTTP_PROXY", proxy)
	if len(exceptions) > 0 {
		_ = os.Setenv("NO_PROXY", strings.Join(exceptions, ","))
	}
	// ProxyFromEnvironment caches its first read. Install an equivalent
	// function directly, but keep loopback/NO_PROXY semantics so Chrome's
	// 127.0.0.1 DevTools endpoint is never sent to the proxy.
	proxyFunc := httpproxy.FromEnvironment().ProxyFunc()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			return proxyFunc(req.URL)
		}
	}
}

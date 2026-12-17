//go:build windows

package netx

import (
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// windowsProxyFunc reads the per-user Internet Settings proxy and returns a
// resolver that honours it. ProxyEnable=0 means a direct connection.
func windowsProxyFunc() func(*http.Request) (*url.URL, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	}
	defer k.Close()

	enable, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	override, _, _ := k.GetStringValue("ProxyOverride")
	if enable == 0 || server == "" {
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	}
	// ProxyServer is either "host:port" or a per-scheme list
	// "http=host:port;https=host:port".
	httpProxy, httpsProxy := parseProxyServer(server)
	bypass := parseOverride(override)

	return func(req *http.Request) (*url.URL, error) {
		host := req.URL.Hostname()
		if bypassHost(host) || matchesOverride(host, bypass) {
			return nil, nil
		}
		raw := httpsProxy
		if req.URL.Scheme == "http" {
			raw = httpProxy
		}
		if raw == "" {
			return nil, nil
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		return url.Parse(raw)
	}
}

// parseProxyServer splits the ProxyServer value into http and https proxies.
func parseProxyServer(server string) (httpProxy, httpsProxy string) {
	if !strings.Contains(server, "=") {
		return server, server
	}
	for _, part := range strings.Split(server, ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(kv[0])) {
		case "http":
			httpProxy = strings.TrimSpace(kv[1])
		case "https":
			httpsProxy = strings.TrimSpace(kv[1])
		}
	}
	if httpProxy == "" {
		httpProxy = httpsProxy
	}
	if httpsProxy == "" {
		httpsProxy = httpProxy
	}
	return
}

// parseOverride splits ProxyOverride into host patterns. "*" means bypass
// everything.
func parseOverride(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ";") {
		p = strings.TrimSpace(strings.ToLower(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// matchesOverride reports whether a host matches one of the bypass patterns.
func matchesOverride(host string, patterns []string) bool {
	h := strings.ToLower(host)
	for _, p := range patterns {
		if p == "*" {
			return true
		}
		// "*.example.com" and ".example.com" are both common spellings.
		trimmed := strings.TrimPrefix(strings.TrimPrefix(p, "*"), ".")
		if trimmed == "" {
			continue
		}
		if h == trimmed || strings.HasSuffix(h, "."+trimmed) {
			return true
		}
	}
	return false
}

package netx

// Windows system proxy support.
//
// Go's http.ProxyFromEnvironment only reads HTTP_PROXY / HTTPS_PROXY from the
// environment. Windows keeps its proxy in the registry, and a user who turns on
// a local proxy (Clash, v2ray, Fiddler, a corporate gateway) expects every
// application to use it — PowerShell, browsers and curl-for-Windows all do.
// A Go program that ignores it cannot reach the internet at all on such a
// machine: that is exactly what happened with Hugging Face downloads, which
// worked from PowerShell and timed out from the app.
//
// ProxyFunc returns a function suitable for http.Transport.Proxy. It prefers
// the environment when set, then the Windows setting, then no proxy.

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	once     sync.Once
	cached   func(*http.Request) (*url.URL, error)
	refresh  time.Time
	cacheTTL = 30 * time.Second
	mu       sync.Mutex
)

// ProxyFunc returns the proxy resolver to use for outbound HTTP.
func ProxyFunc(req *http.Request) (*url.URL, error) {
	// An explicit environment variable always wins, and Go already handles it.
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("HTTP_PROXY") != "" ||
		os.Getenv("https_proxy") != "" || os.Getenv("http_proxy") != "" {
		return http.ProxyFromEnvironment(req)
	}
	if runtime.GOOS != "windows" {
		return nil, nil
	}
	mu.Lock()
	if cached == nil || time.Since(refresh) > cacheTTL {
		cached = windowsProxyFunc()
		refresh = time.Now()
	}
	fn := cached
	mu.Unlock()
	return fn(req)
}

// bypassHosts holds hosts that must never go through the proxy: loopback and
// the private ranges, so a local cluster is never routed through an external
// proxy even when one is configured.
func bypassHost(host string) bool {
	h := strings.ToLower(host)
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	if h == "" || h == "localhost" {
		return true
	}
	if strings.HasPrefix(h, "127.") || strings.HasPrefix(h, "10.") ||
		strings.HasPrefix(h, "192.168.") || strings.HasPrefix(h, "169.254.") {
		return true
	}
	// 172.16.0.0/12
	if ip := net.ParseIP(h); ip != nil {
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 {
			return true
		}
	}
	return false
}

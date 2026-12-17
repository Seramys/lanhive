//go:build !windows

package netx

import (
	"net/http"
	"net/url"
)

// windowsProxyFunc is a no-op off Windows: the environment is the only proxy
// source there, and ProxyFunc already handled it.
func windowsProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(*http.Request) (*url.URL, error) { return nil, nil }
}

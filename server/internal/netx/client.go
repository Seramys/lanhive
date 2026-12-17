package netx

// Client helpers so every outbound call uses the same transport: one that
// honours the Windows system proxy, bounds connection setup, and keeps
// connections alive between requests. Callers pass only their own timeout.

import (
	"net"
	"net/http"
	"time"
)

// transport is shared by every outbound client. Proxy is the resolver above;
// the rest are the defaults that keep a hung server from holding a request
// forever while still allowing a slow first byte from an inference engine.
var transport = &http.Transport{
	Proxy: ProxyFunc,
	DialContext: (&net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	TLSHandshakeTimeout:   15 * time.Second,
	ResponseHeaderTimeout: 10 * time.Minute,
	IdleConnTimeout:       90 * time.Second,
	MaxIdleConnsPerHost:   8,
	ForceAttemptHTTP2:     true,
}

// Client returns an HTTP client with the shared transport. A zero timeout
// means "no overall limit"; the transport still bounds dial and header waits.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: transport, Timeout: timeout}
}

// Transport exposes the shared transport for callers that build their own
// client (an SSE adapter, for example).
func Transport() *http.Transport { return transport }

// Package web embeds the built frontend. `go build` works even before the
// frontend is built because of the fallback handler below.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed dist
var dist embed.FS

// Handler serves the SPA, falling back to index.html for client-side routes.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return placeholder()
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// If the build produced nothing useful, serve the placeholder.
		if _, err := fs.Stat(sub, strings.TrimPrefix(r.URL.Path, "/")); err != nil {
			if _, err := fs.Stat(sub, "index.html"); err != nil {
				placeholder().ServeHTTP(w, r)
				return
			}
			// SPA route → index.html
			r.URL.Path = "/"
		}
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
}

func placeholder() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Lanhive</title>
<body style="font-family:system-ui;background:#F4F6FA;color:#0F172A;display:grid;place-items:center;height:100vh;margin:0">
<div style="max-width:520px;text-align:center">
<h1 style="font-size:22px">Lanhive 协调器运行中</h1>
<p style="color:#475569">前端尚未构建。运行 <code>cd web &amp;&amp; npm install &amp;&amp; npm run build</code>
，然后重新启动（或直接访问 <code>/api/state</code> 查看数据）。</p>
</div></body>`))
	})
}

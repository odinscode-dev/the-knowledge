// Package webui embeds and serves the built frontend (frontend/dist, an Angular
// SPA) from inside the Go binary — see backend/Dockerfile's frontend-build
// stage, which runs the real `pnpm --dir frontend build` and overwrites
// dist/ with its output before the Go build stage compiles, so a built image
// serves the real app rather than the dist/index.html placeholder committed
// here (needed so go:embed has something to embed outside Docker too).
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
)

//go:embed all:dist
var embedded embed.FS

// Handler serves the SPA: an exact static file if the request path matches
// one (JS/CSS/fonts/images under /assets, favicon, ...), otherwise the app
// shell (index.html) — client-side routes (/documents/abc, /search?q=…)
// have no matching file and must answer 200 with the shell, which then reads
// the address and renders the right view itself. A path that looks like a file
// (its last segment has an extension) and does not exist is a plain 404: a
// stale page asking for an asset a newer build no longer has must not be
// handed HTML in its place.
func Handler() http.Handler {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		// Only possible if the embed directive above and this Sub call
		// disagree, which would be a build-time programming error, not a
		// runtime condition — panic is appropriate over a silent 404 for
		// every request.
		panic("webui: dist embed: " + err.Error())
	}
	shell, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		panic("webui: dist/index.html: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(dist))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := fileNameFor(r.URL.Path)
		if name == "." || name == "index.html" {
			serveShell(w, r, shell)
			return
		}
		if _, err := fs.Stat(dist, name); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		serveShell(w, r, shell)
	})
}

// serveShell answers with index.html itself. Not through the file server: it
// redirects a request for /index.html to "/", which would throw the address of
// a client route away. no-cache so a new build's shell (which names the new
// hashed assets) is picked up at once.
func serveShell(w http.ResponseWriter, r *http.Request, shell []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(shell)
	}
}

// fileNameFor turns a URL path into the fs.FS-relative name fs.Stat expects
// (no leading slash; "/" itself becomes "."). fs.FS names never start with
// "/" or contain "..", which is fine here: the only caller is fs.Stat, whose
// error we treat as "no such static file", not evidence of a valid path.
func fileNameFor(urlPath string) string {
	name := urlPath
	for len(name) > 0 && name[0] == '/' {
		name = name[1:]
	}
	if name == "" {
		return "."
	}
	return name
}

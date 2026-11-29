// Package static serves the built web app: real files as they are, and
// index.html for app routes so the single-page app can handle them.
package static

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// dist holds the built web app from `make web-build` (vite build). Only
// dist/.gitkeep is committed, so a fresh clone builds without Node.
//
//go:embed all:dist
var dist embed.FS

// placeholder is a one-page app served when dist has no build.
//
//go:embed placeholder
var placeholder embed.FS

// Dist returns the embedded build output, or the placeholder page when the
// web app was not built before `go build`.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the embed directive guarantees dist exists
	}
	if _, err := fs.Stat(sub, "index.html"); err == nil {
		return sub
	}
	sub, err = fs.Sub(placeholder, "placeholder")
	if err != nil {
		panic(err)
	}
	return sub
}

// Handler serves files from root. A path with no file extension that does
// not exist gets index.html (an app route). A missing path with an extension
// gets 404, so a broken asset link fails loudly instead of returning HTML.
func Handler(root fs.FS) http.Handler {
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}

		info, err := fs.Stat(root, name)
		if err == nil && info.IsDir() {
			// Never list a directory (http.FileServer would). A directory is
			// treated like an unknown path: 404 under assets/ (and assets
			// itself), where only files are meaningful, and index.html for
			// every other directory, as for any app route.
			if name == "assets" || strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			serveIndex(w, r, root)
			return
		}
		if err != nil {
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
			serveIndex(w, r, root)
			return
		}

		if name == "index.html" {
			serveIndex(w, r, root)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// Vite puts a content hash in every file name under assets/.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, root fs.FS) {
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, root, "index.html")
}

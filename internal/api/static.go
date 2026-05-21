package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// spaFileServer serves the built single-page app from dir. A request that
// matches a real file is served as-is; every other path falls through to
// index.html so the SPA's client-side router can handle it.
//
// When dir has no index.html — e.g. local API-only development, where the
// frontend runs on its own Vite dev server — every request gets a plain JSON
// 404 and the API is left untouched.
func spaFileServer(dir string) http.HandlerFunc {
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		return func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not found")
		}
	}

	fileServer := http.FileServer(http.Dir(dir))
	return func(w http.ResponseWriter, r *http.Request) {
		// filepath.Clean collapses any "..", so the lookup cannot escape dir.
		rel := filepath.Clean("/" + r.URL.Path)
		if rel != "/" {
			if info, err := os.Stat(filepath.Join(dir, rel)); err == nil && !info.IsDir() {
				// Vite emits content-hashed asset filenames — cache them hard.
				if strings.HasPrefix(rel, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// No such file — hand back the SPA shell for client-side routing.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, index)
	}
}

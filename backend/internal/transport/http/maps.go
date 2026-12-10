package http

import (
	"net/http"

	"github.com/nim-sam/tandem/backend/internal/mapassets"
)

// registerMapRoutes serves the map page's renderer and label glyphs, embedded
// in the backend: /map/maplibre-gl.js, /map/maplibre-gl.css, /map/glyphs/...
// The map tiles themselves come from an online tile server (see the app's
// components/map/style.ts), so the map needs a connection; routes do not.
func (s *Server) registerMapRoutes() {
	static := http.StripPrefix("/map/", http.FileServerFS(mapassets.FS))
	s.mux.Handle("GET /map/", cacheFor(static, "public, max-age=604800"))
}

func cacheFor(h http.Handler, value string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", value)
		h.ServeHTTP(w, r)
	})
}

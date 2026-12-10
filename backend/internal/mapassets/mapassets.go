// Package mapassets embeds what the app's map page loads besides tiles:
// MapLibre GL JS and the glyphs for its labels. Regenerate with
// scripts/data/fetch_map_assets.sh.
package mapassets

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

// FS serves maplibre-gl.js, maplibre-gl.css and glyphs/{font}/{range}.pbf.
var FS, _ = fs.Sub(static, "static")

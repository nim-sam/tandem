#!/usr/bin/env bash
# Fetches what the in-app map needs so it draws without the internet:
#   - MapLibre GL JS (the renderer), from the npm registry
#   - Noto Sans glyphs for map labels, copied from the MOTIS web UI in ./routing
#     (Latin, Latin Extended and punctuation: enough for Montreal's names)
# The backend embeds these and serves them under /map/. Map tiles come from
# MOTIS itself (see the tiles: block in scripts/routing/setup_routing.sh).
#
# Usage: scripts/data/fetch_map_assets.sh   (after make routing)
set -euo pipefail

MAPLIBRE_VERSION="4.7.1"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$ROOT/backend/internal/mapassets/static"
GLYPHS_SRC="$ROOT/routing/ui/glyphs"
RANGES="0-255 256-511 8192-8447"

mkdir -p "$OUT/glyphs"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "Downloading MapLibre GL JS $MAPLIBRE_VERSION..."
curl -fsSL "https://registry.npmjs.org/maplibre-gl/-/maplibre-gl-$MAPLIBRE_VERSION.tgz" | tar xz -C "$TMP"
cp "$TMP/package/dist/maplibre-gl.js" "$TMP/package/dist/maplibre-gl.css" "$OUT/"
cp "$TMP/package/LICENSE.txt" "$OUT/maplibre-gl.LICENSE.txt"

if [ ! -d "$GLYPHS_SRC" ]; then
  echo "No glyphs at $GLYPHS_SRC: run 'make routing' first." >&2
  exit 1
fi
for font in "Noto Sans Regular" "Noto Sans Bold"; do
  mkdir -p "$OUT/glyphs/$font"
  for range in $RANGES; do
    cp "$GLYPHS_SRC/$font/$range.pbf" "$OUT/glyphs/$font/"
  done
done
echo "Map assets written to ${OUT#"$ROOT"/} ($(du -sh "$OUT" | cut -f1))."

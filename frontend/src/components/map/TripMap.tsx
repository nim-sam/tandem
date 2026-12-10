import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Platform, StyleSheet, View } from 'react-native';
import { WebView } from 'react-native-webview';
import { API_ORIGIN } from '../../api/client';
import { Route } from '../../types';
import { LivePosition } from '../../hooks/useLiveLocation';
import { inkOn, lineColor, useAppTheme } from '../../theme';
import { ARTM_BOUNDS, mapStyle } from './style';

interface Props {
  route: Route | null; // null: just the map and the user's position
  position: LivePosition | null;
  focus: { leg: number | null; nonce: number }; // which stretch to frame (null: the whole trip); nonce re-frames
  locate: number; // bump to centre on the user's position
}

// What the page understands, sent with send().
type Message =
  | { type: 'position'; latitude: number; longitude: number; accuracy: number }
  | { type: 'frame'; leg: number | null }
  | { type: 'locate' };

// A map of one trip, in the manner of a maps app: each stretch drawn as its
// own section (walking as a row of dots, a vehicle as a solid band in its
// line's colour with the line's number on it), a marker at every change, a pin
// at the destination, and a blue dot where the user is.
//
// It is a MapLibre map inside a web view (an iframe on web). The page must
// have a real origin (see blobUrl below). The renderer and label glyphs are
// served by the backend under /map/; the map tiles come from an online tile
// server (style.ts), so the map needs a connection. Without one, the trip is
// still drawn on a plain background with a note, and every route and time is
// unaffected: those come from the routing engine on the phone.
export const TripMap: React.FC<Props> = ({ route, position, focus, locate }) => {
  const theme = useAppTheme();
  const frame = useRef<HTMLIFrameElement | null>(null);
  const web = useRef<React.ComponentRef<typeof WebView>>(null);
  const [ready, setReady] = useState(0); // counts page loads

  const html = useMemo(() => {
    const legs = (route?.nodes ?? [])
      .filter((n) => n.polyline)
      .map((n) => {
        const color = lineColor(n.mode, n.route_color, theme.dark);
        return {
          points: n.polyline,
          precision: n.polyline_precision ?? 5,
          color,
          ink: inkOn(color),
          walk: n.mode === 'walk',
          code: n.mode === 'walk' ? '' : n.line_code ?? '',
          from: n.station_or_stop_name ?? '',
          label: n.mode === 'walk' ? 'Walk' : n.transit_line ?? n.mode,
        };
      });
    const ends = route
      ? [
          [route.origin_location.latitude, route.origin_location.longitude, route.origin_location.name],
          [route.destination_location.latitude, route.destination_location.longitude, route.destination_location.name],
        ]
      : [];
    const walkColor = theme.dark ? '#8AB4F8' : '#1A73E8';
    const style = mapStyle(API_ORIGIN, theme.dark);

    return `<!doctype html><html><head>
<meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1, user-scalable=no">
<link rel="stylesheet" href="${API_ORIGIN}/map/maplibre-gl.css">
<style>
  html, body, #map { height: 100%; margin: 0; background: ${theme.colors.surfaceVariant}; }
  .maplibregl-ctrl-attrib { font: 10px system-ui, sans-serif; }
  .maplibregl-popup-content { font: 13px system-ui, sans-serif; padding: 8px 12px; border-radius: 8px; }
  .me { width: 18px; height: 18px; border-radius: 50%; background: #1A73E8; border: 3px solid #fff;
        box-shadow: 0 1px 6px rgba(0,0,0,0.45); box-sizing: border-box; }
  .code { padding: 2px 7px; border-radius: 6px; font: 700 12px system-ui, sans-serif; white-space: nowrap;
          border: 2px solid #fff; box-shadow: 0 1px 4px rgba(0,0,0,0.35); pointer-events: none; }
  #offline { display: none; position: absolute; top: 84px; left: 50%; transform: translateX(-50%); z-index: 2;
             padding: 7px 14px; border-radius: 999px; white-space: nowrap; pointer-events: none;
             background: ${theme.colors.surface}; color: ${theme.colors.onSurfaceVariant};
             font: 13px system-ui, sans-serif; box-shadow: 0 1px 6px rgba(0,0,0,0.2); }
  #fail { display: none; height: 100%; align-items: center; justify-content: center;
          color: ${theme.colors.onSurfaceVariant}; font: 14px system-ui, sans-serif; text-align: center; padding: 16px; }
</style></head><body>
<div id="map"></div><div id="offline">The map needs a connection. Routes work offline.</div>
<div id="fail">The map could not load.</div>
<script src="${API_ORIGIN}/map/maplibre-gl.js"></script>
<script>
(function () {
  function fail() {
    document.getElementById('map').style.display = 'none';
    document.getElementById('fail').style.display = 'flex';
    window.tandem = function () {};
  }
  if (typeof maplibregl === 'undefined') return fail();

  var legs = ${JSON.stringify(legs)};
  var ends = ${JSON.stringify(ends)};

  function decode(str, precision) { // -> [lng, lat] pairs
    var index = 0, lat = 0, lng = 0, out = [], factor = Math.pow(10, precision);
    while (index < str.length) {
      var coords = [0, 0];
      for (var k = 0; k < 2; k++) {
        var result = 0, shift = 0, b;
        do { b = str.charCodeAt(index++) - 63; result |= (b & 0x1f) << shift; shift += 5; } while (b >= 0x20);
        coords[k] = (result & 1) ? ~(result >> 1) : (result >> 1);
      }
      lat += coords[0]; lng += coords[1];
      out.push([lng / factor, lat / factor]);
    }
    return out;
  }
  function esc(s) { return String(s).replace(/[&<>"]/g, function (c) { return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]; }); }
  function el(html) { var d = document.createElement('div'); d.innerHTML = html; return d.firstChild; }
  function popup(text) { return new maplibregl.Popup({ offset: 12, closeButton: false }).setHTML(esc(text)); }

  var map;
  try {
    map = new maplibregl.Map({
      container: 'map', style: ${JSON.stringify(style)},
      center: [-73.5617, 45.5088], zoom: 11, // Montreal
      maxBounds: ${JSON.stringify(ARTM_BOUNDS)}, minZoom: 8,
      maxZoom: 19, // street level; closer shows no more detail, only magnified gaps
      attributionControl: false, pitchWithRotate: false, dragRotate: false,
    });
  } catch (e) { return fail(); } // no WebGL
  // Tiles are online: say so while they cannot load, and stop once one does.
  var offline = document.getElementById('offline');
  map.on('error', function (e) {
    if (e.sourceId === 'osm' || e.tile) offline.style.display = 'block';
    else console.warn('map:', e.error && e.error.message);
  });
  map.on('sourcedata', function (e) { if (e.sourceId === 'osm' && e.tile) offline.style.display = 'none'; });
  map.touchZoomRotate.disableRotation();
  map.addControl(new maplibregl.AttributionControl({ compact: true }), 'bottom-left'); // the buttons sit bottom right

  var all = [], shapes = [];
  var walks = [], rides = [], changes = [], prevEnd = null;
  legs.forEach(function (leg, i) {
    var pts = decode(leg.points, leg.precision);
    // Each leg starts where the one before it ends. Their shapes come from
    // different sources (street routing, the line's route shape) and can
    // start a metre or so apart, which shows as a gap up close; joined, the
    // change marker sits on both lines. Only small gaps are closed.
    if (pts.length && prevEnd && near(prevEnd, pts[0], 30)) pts[0] = prevEnd;
    if (pts.length) prevEnd = pts[pts.length - 1];
    shapes.push(pts);
    if (!pts.length) return;
    all = all.concat(pts);
    var f = { type: 'Feature', properties: { color: leg.color, label: leg.label }, geometry: { type: 'LineString', coordinates: pts } };
    (leg.walk ? walks : rides).push(f);
    if (!leg.walk && leg.code) {
      new maplibregl.Marker({ element: el('<span class="code" style="background:' + leg.color + ';color:' + leg.ink + '">' + esc(leg.code) + '</span>') })
        .setLngLat(pts[Math.floor(pts.length / 2)]).addTo(map);
    }
    if (i > 0) changes.push({ type: 'Feature', properties: { label: leg.from }, geometry: { type: 'Point', coordinates: pts[0] } });
  });
  if (ends.length) {
    all.push([ends[0][1], ends[0][0]], [ends[1][1], ends[1][0]]);
    changes.push({ type: 'Feature', properties: { label: 'Start: ' + ends[0][2], start: true }, geometry: { type: 'Point', coordinates: [ends[0][1], ends[0][0]] } });
    new maplibregl.Marker({ anchor: 'bottom', element: el('<svg width="30" height="42" viewBox="0 0 30 42"><path d="M15 1C7.3 1 1 7.2 1 14.9 1 25.4 15 41 15 41s14-15.6 14-26.1C29 7.2 22.7 1 15 1z" fill="#EA4335" stroke="#fff" stroke-width="2"/><circle cx="15" cy="15" r="5" fill="#fff"/></svg>') })
      .setLngLat([ends[1][1], ends[1][0]]).setPopup(popup('Destination: ' + ends[1][2])).addTo(map);
  }
  function near(a, b, meters) { // a, b: [lng, lat]
    var dy = (a[1] - b[1]) * 111320, dx = (a[0] - b[0]) * 111320 * Math.cos(a[1] * Math.PI / 180);
    return Math.sqrt(dx * dx + dy * dy) <= meters;
  }
  function collection(features) { return { type: 'FeatureCollection', features: features }; }

  map.on('load', function () {
    map.addSource('walks', { type: 'geojson', data: collection(walks) });
    map.addSource('rides', { type: 'geojson', data: collection(rides) });
    map.addSource('changes', { type: 'geojson', data: collection(changes) });
    map.addSource('halo', { type: 'geojson', data: collection([]) });
    // Walking: a row of round dots, each a small icon (a white ring around the
    // walk colour) set along the line. Dash patterns would stretch into ovals.
    var r = 2 * (window.devicePixelRatio || 1), size = Math.ceil(r * 6), dot = document.createElement('canvas'); // 12 px across
    dot.width = dot.height = size;
    var g = dot.getContext('2d');
    g.fillStyle = '#ffffff'; g.beginPath(); g.arc(size / 2, size / 2, size / 2, 0, 2 * Math.PI); g.fill();
    g.fillStyle = '${walkColor}'; g.beginPath(); g.arc(size / 2, size / 2, size / 2 - r, 0, 2 * Math.PI); g.fill();
    map.addImage('walk-dot', g.getImageData(0, 0, size, size), { pixelRatio: r / 2 });
    map.addLayer({ id: 'walk-hit', type: 'line', source: 'walks', paint: { 'line-color': '#000000', 'line-opacity': 0, 'line-width': 14 } });
    map.addLayer({ id: 'walk', type: 'symbol', source: 'walks', layout: {
      'symbol-placement': 'line', 'symbol-spacing': 13, 'icon-image': 'walk-dot',
      'icon-allow-overlap': true, 'icon-ignore-placement': true, 'icon-rotation-alignment': 'map' } });
    var band = { 'line-cap': 'round', 'line-join': 'round' };
    map.addLayer({ id: 'ride-casing', type: 'line', source: 'rides', layout: band, paint: { 'line-color': '#ffffff', 'line-opacity': 0.95, 'line-width': 11 } });
    map.addLayer({ id: 'ride', type: 'line', source: 'rides', layout: band, paint: { 'line-color': ['get', 'color'], 'line-width': 7 } });
    map.addLayer({ id: 'halo', type: 'fill', source: 'halo', paint: { 'fill-color': '#1A73E8', 'fill-opacity': 0.12, 'fill-outline-color': 'rgba(26,115,232,0.35)' } });
    // where you change: a white stop marker
    map.addLayer({ id: 'changes', type: 'circle', source: 'changes', paint: {
      'circle-radius': ['case', ['get', 'start'], 7, 6], 'circle-color': '#ffffff',
      'circle-stroke-color': '#3C4043', 'circle-stroke-width': ['case', ['get', 'start'], 3, 2.5] } });
    ['walk-hit', 'ride', 'changes'].forEach(function (layer) {
      map.on('click', layer, function (e) { popup(e.features[0].properties.label).setLngLat(e.lngLat).addTo(map); });
    });
    if (me) drawHalo();
  });

  function frame(leg) {
    var pts = leg === null || leg === undefined ? all : shapes[leg];
    if (pts && pts.length) {
      var b = new maplibregl.LngLatBounds(pts[0], pts[0]);
      pts.forEach(function (p) { b.extend(p); });
      map.fitBounds(b, { padding: 44, maxZoom: 17, duration: 0 });
    }
  }

  var me = null, fix = null, followed = false;
  function circle(lng, lat, meters) { // a polygon approximating the accuracy circle
    var pts = [], dLat = meters / 111320, dLng = dLat / Math.cos(lat * Math.PI / 180);
    for (var i = 0; i <= 48; i++) { var a = i / 48 * 2 * Math.PI; pts.push([lng + dLng * Math.cos(a), lat + dLat * Math.sin(a)]); }
    return { type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [pts] } };
  }
  function drawHalo() {
    var src = map.getSource('halo');
    if (src && fix) src.setData(collection([circle(fix[0], fix[1], fix[2])]));
  }
  function place(lat, lon, accuracy) {
    fix = [lon, lat, accuracy];
    if (!me) {
      me = new maplibregl.Marker({ element: el('<div class="me"></div>') }).setLngLat([lon, lat]).setPopup(popup('You are here')).addTo(map);
      if (!all.length && !followed) { followed = true; map.jumpTo({ center: [lon, lat], zoom: 15 }); }
    } else {
      me.setLngLat([lon, lat]);
    }
    drawHalo();
  }

  window.tandem = function (m) {
    if (!m || !m.type) return;
    if (m.type === 'position') place(m.latitude, m.longitude, m.accuracy || 0);
    if (m.type === 'frame') frame(m.leg);
    if (m.type === 'locate' && me) map.easeTo({ center: me.getLngLat(), zoom: Math.max(map.getZoom(), 16) });
  };
  window.addEventListener('message', function (e) { window.tandem(e.data); });
  if (window.ResizeObserver) new ResizeObserver(function () { map.resize(); }).observe(document.getElementById('map'));
  frame(null);
})();
</script></body></html>`;
  }, [route, theme]);

  // On web the page is loaded from a blob URL, not srcdoc: a srcdoc page's
  // location.origin is "null", and MapLibre then drops every message from its
  // worker (it checks their origin), so the style never loads and nothing draws.
  const blobUrl = useMemo(
    () => (Platform.OS === 'web' ? URL.createObjectURL(new Blob([html], { type: 'text/html' })) : ''),
    [html],
  );
  useEffect(() => () => {
    if (blobUrl) URL.revokeObjectURL(blobUrl);
  }, [blobUrl]);

  const send = (message: Message) => {
    if (Platform.OS === 'web') frame.current?.contentWindow?.postMessage(message, '*');
    else web.current?.injectJavaScript(`window.tandem && window.tandem(${JSON.stringify(message)}); true;`);
  };

  // A page that has just loaded knows nothing yet: tell it where the user is.
  useEffect(() => {
    if (ready && position) send({ type: 'position', ...position });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, position]);
  useEffect(() => {
    if (ready && focus.nonce > 0) send({ type: 'frame', leg: focus.leg });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focus]);
  useEffect(() => {
    if (ready && locate > 0) send({ type: 'locate' });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [locate]);

  return (
    <View style={styles.fill}>
      {Platform.OS === 'web' ? (
        React.createElement('iframe', {
          ref: frame,
          src: blobUrl,
          title: 'Map of the trip',
          onLoad: () => setReady((n) => n + 1),
          style: { border: 0, width: '100%', height: '100%' },
        })
      ) : (
        <WebView
          ref={web}
          originWhitelist={['*']}
          // Same origin as the backend, so the page may load /map/ over plain http.
          source={{ html, baseUrl: `${API_ORIGIN}/` }}
          style={styles.web}
          onLoadEnd={() => setReady((n) => n + 1)}
        />
      )}
    </View>
  );
};

const styles = StyleSheet.create({
  fill: { flex: 1 },
  web: { flex: 1, backgroundColor: 'transparent' },
});

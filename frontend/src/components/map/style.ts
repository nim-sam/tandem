// A MapLibre style for OpenStreetMap vector tiles in the Shortbread schema
// (layers land, water_polygons, buildings, streets, street_labels,
// place_labels), served by VersaTiles' free public server: the map needs a
// connection. Routes and timetables do not; they come from the backend and
// the routing engine on the phone. The renderer and label glyphs are served
// by the backend under /map/.
//
// The colours follow DESIGN.md: one calm blue hue for the ground, streets and
// labels, with green kept for parks because the app is about walks through them.

interface Palette {
  ground: string;
  park: string;
  forest: string;
  water: string;
  building: string;
  major: string;
  majorCasing: string;
  minor: string;
  path: string;
  rail: string;
  label: string;
  halo: string;
  place: string;
}

const LIGHT: Palette = {
  ground: '#EEF2F8',
  park: '#D5E8D1',
  forest: '#C4DEC0',
  water: '#BCD2EE',
  building: '#E1E7F1',
  major: '#FFFFFF',
  majorCasing: '#C5D2E8',
  minor: '#FFFFFF',
  path: '#D3DCEA',
  rail: '#A7B4C9',
  label: '#5B6B84',
  halo: '#F1F5FC',
  place: '#14243D',
};

const DARK: Palette = {
  ground: '#0D1626',
  park: '#15302A',
  forest: '#163426',
  water: '#0F2747',
  building: '#1A2840',
  major: '#2C3E5E',
  majorCasing: '#24344F',
  minor: '#223352',
  path: '#24344F',
  rail: '#4A5C7C',
  label: '#9DABC4',
  halo: '#0D1626',
  place: '#E4EAF5',
};

const PARKS = ['park', 'garden', 'playground', 'village_green', 'recreation_ground', 'golf_course', 'allotments', 'grass', 'meadow', 'cemetery'];
const FORESTS = ['forest', 'wood', 'nature_reserve', 'scrub'];
const MAJOR = ['motorway', 'trunk', 'primary', 'secondary', 'tertiary'];
const MINOR = ['residential', 'unclassified', 'living_street', 'service', 'pedestrian'];
const PATHS = ['footway', 'path', 'cycleway', 'steps', 'track'];
const RAIL = ['rail', 'light_rail', 'subway', 'tram', 'narrow_gauge', 'funicular', 'monorail'];

// The ARTM's territory (the Montreal metropolitan community, Kahnawake and
// Saint-Jérôme), as a box with a little margin: the map cannot be panned
// beyond it, since there is neither map data nor transit outside.
export const ARTM_BOUNDS: [[number, number], [number, number]] = [
  [-74.35, 45.2], // south-west: past Hudson and Beauharnois
  [-73.1, 45.92], // north-east: past Mont-Saint-Hilaire and Contrecoeur
];

// Line width that grows with zoom: [zoom, width] stops.
const width = (...stops: [number, number][]) => ['interpolate', ['exponential', 1.5], ['zoom'], ...stops.flat()];

// VersaTiles: free, no key, OpenStreetMap data. https://versatiles.org
// Tiles go up to zoom 14 and are drawn larger beyond that.
const TILES = 'https://tiles.versatiles.org/tiles/osm/{z}/{x}/{y}';

export function mapStyle(origin: string, dark: boolean): object {
  const c = dark ? DARK : LIGHT;
  const font = ['Noto Sans Regular'];
  return {
    version: 8,
    glyphs: `${origin}/map/glyphs/{fontstack}/{range}.pbf`,
    sources: {
      osm: {
        type: 'vector',
        tiles: [TILES],
        maxzoom: 14,
        attribution: '© OpenStreetMap contributors · VersaTiles',
      },
    },
    layers: [
      { id: 'ground', type: 'background', paint: { 'background-color': c.ground } },
      { id: 'parks', type: 'fill', source: 'osm', 'source-layer': 'land', filter: ['in', ['get', 'kind'], ['literal', PARKS]], paint: { 'fill-color': c.park } },
      { id: 'forests', type: 'fill', source: 'osm', 'source-layer': 'land', filter: ['in', ['get', 'kind'], ['literal', FORESTS]], paint: { 'fill-color': c.forest } },
      { id: 'ocean', type: 'fill', source: 'osm', 'source-layer': 'ocean', paint: { 'fill-color': c.water } },
      { id: 'water', type: 'fill', source: 'osm', 'source-layer': 'water_polygons', paint: { 'fill-color': c.water } },
      { id: 'rivers', type: 'line', source: 'osm', 'source-layer': 'water_lines', paint: { 'line-color': c.water, 'line-width': width([10, 0.5], [18, 6]) } },
      { id: 'buildings', type: 'fill', source: 'osm', 'source-layer': 'buildings', minzoom: 14, paint: { 'fill-color': c.building, 'fill-opacity': ['interpolate', ['linear'], ['zoom'], 14, 0, 15, 1] } },
      { id: 'paths', type: 'line', source: 'osm', 'source-layer': 'streets', minzoom: 14, filter: ['in', ['get', 'kind'], ['literal', PATHS]], layout: { 'line-cap': 'round' }, paint: { 'line-color': c.path, 'line-width': width([14, 0.6], [18, 2.5]) } },
      { id: 'minor', type: 'line', source: 'osm', 'source-layer': 'streets', minzoom: 12, filter: ['in', ['get', 'kind'], ['literal', MINOR]], layout: { 'line-cap': 'round', 'line-join': 'round' }, paint: { 'line-color': c.minor, 'line-width': width([12, 0.5], [18, 12]) } },
      { id: 'major-casing', type: 'line', source: 'osm', 'source-layer': 'streets', filter: ['in', ['get', 'kind'], ['literal', MAJOR]], layout: { 'line-cap': 'round', 'line-join': 'round' }, paint: { 'line-color': c.majorCasing, 'line-width': width([8, 0.8], [18, 20]) } },
      { id: 'major', type: 'line', source: 'osm', 'source-layer': 'streets', filter: ['in', ['get', 'kind'], ['literal', MAJOR]], layout: { 'line-cap': 'round', 'line-join': 'round' }, paint: { 'line-color': c.major, 'line-width': width([8, 0.5], [18, 17]) } },
      { id: 'rail', type: 'line', source: 'osm', 'source-layer': 'streets', filter: ['all', ['in', ['get', 'kind'], ['literal', RAIL]], ['!', ['to-boolean', ['get', 'tunnel']]]], paint: { 'line-color': c.rail, 'line-width': width([10, 0.6], [18, 2.5]), 'line-dasharray': [3, 2] } },
      {
        id: 'street-names', type: 'symbol', source: 'osm', 'source-layer': 'street_labels', minzoom: 14,
        filter: ['all', ['has', 'name'], ['in', ['get', 'kind'], ['literal', [...MAJOR, ...MINOR]]]],
        layout: { 'symbol-placement': 'line', 'text-field': ['get', 'name'], 'text-font': font, 'text-size': 11, 'text-max-angle': 30 },
        paint: { 'text-color': c.label, 'text-halo-color': c.halo, 'text-halo-width': 1.5 },
      },
      // Towns and boroughs from afar, neighbourhoods only up close. Names of
      // one or two characters are left out: Brossard's sectors are mapped as
      // "A", "B", "C"..., which reads as scattered letters.
      {
        id: 'places', type: 'symbol', source: 'osm', 'source-layer': 'place_labels',
        filter: ['all',
          ['>', ['length', ['get', 'name']], 2],
          ['any',
            ['in', ['get', 'kind'], ['literal', ['city', 'town', 'suburb', 'village']]],
            ['all', ['in', ['get', 'kind'], ['literal', ['neighbourhood', 'quarter']]], ['>=', ['zoom'], 13]],
          ],
        ],
        layout: {
          'text-field': ['get', 'name'], 'text-font': font,
          'text-size': ['match', ['get', 'kind'], ['city', 'town'], 15, 12],
          'text-max-width': 8,
        },
        paint: { 'text-color': c.place, 'text-halo-color': c.halo, 'text-halo-width': 1.5 },
      },
    ],
  };
}

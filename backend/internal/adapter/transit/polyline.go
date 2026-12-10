package transit

import (
	"math"

	"github.com/nim-sam/tandem/backend/internal/domain"
)

// Point is a lat/lon pair.
type Point struct{ Lat, Lon float64 }

// DecodePolyline decodes a Google-style encoded polyline. precision is the
// number of decimal digits (5 for Google, 6 for MOTIS/Valhalla).
func DecodePolyline(encoded string, precision int) []Point {
	if precision <= 0 {
		precision = 5
	}
	factor := math.Pow10(precision)
	var pts []Point
	lat, lon := 0, 0
	for i := 0; i < len(encoded); {
		for _, target := range []*int{&lat, &lon} {
			result, shift := 0, uint(0)
			for i < len(encoded) {
				b := int(encoded[i]) - 63
				i++
				result |= (b & 0x1f) << shift
				shift += 5
				if b < 0x20 {
					break
				}
			}
			if result&1 != 0 {
				*target += ^(result >> 1)
			} else {
				*target += result >> 1
			}
		}
		pts = append(pts, Point{float64(lat) / factor, float64(lon) / factor})
	}
	return pts
}

// HaversineMeters is the great-circle distance between two points.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371000.0
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// PathMeters is the length of a decoded polyline.
func PathMeters(pts []Point) float64 {
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += HaversineMeters(pts[i-1].Lat, pts[i-1].Lon, pts[i].Lat, pts[i].Lon)
	}
	return total
}

// EncodePolyline is the inverse of DecodePolyline.
func EncodePolyline(pts []Point, precision int) string {
	if precision <= 0 {
		precision = 5
	}
	factor := math.Pow10(precision)
	var b []byte
	prevLat, prevLon := 0, 0
	for _, p := range pts {
		lat, lon := int(math.Round(p.Lat*factor)), int(math.Round(p.Lon*factor))
		for _, d := range []int{lat - prevLat, lon - prevLon} {
			v := d << 1
			if d < 0 {
				v = ^v
			}
			for v >= 0x20 {
				b = append(b, byte((0x20|(v&0x1f))+63))
				v >>= 5
			}
			b = append(b, byte(v+63))
		}
		prevLat, prevLon = lat, lon
	}
	return string(b)
}

// A transit leg's shape is the line's route shape cut at the points nearest
// its two stops. Where the shape runs past a platform and turns back (REM
// stations, metro terminals, bus loops), the cut keeps that spur, and the line
// on the map overshoots the stop and doubles back to it. In tunnels the shape
// has few points, so a spur can be one straight segment out and one back,
// over a kilometre each (the REM at Édouard-Montpetit). TrimStopSpurs cuts the
// shape where it first reaches the alighting stop, and where it last leaves
// the boarding stop, when what lies beyond is such an out-and-back.
const (
	spurWindowMeters = 3000 // how far from each end a spur is looked for
	spurReachMeters  = 20   // how close the line must pass to count as reaching the stop
	spurTrackMeters  = 60   // how far apart the way out and the way back may run (two tracks)
)

func TrimStopSpurs(pts []Point, from, to Point) []Point {
	if len(pts) < 3 {
		return pts
	}
	pts = trimTail(pts, to)
	rev := make([]Point, len(pts))
	for i, p := range pts {
		rev[len(pts)-1-i] = p
	}
	rev = trimTail(rev, from)
	out := make([]Point, len(rev))
	for i, p := range rev {
		out[len(rev)-1-i] = p
	}
	return out
}

// trimTail ends pts at the first point, within the last spurWindowMeters of
// the path, where it comes within spurReachMeters of stop and from which the
// rest of the path goes out and comes back the same way.
func trimTail(pts []Point, stop Point) []Point {
	// The segment the window starts in (whole segments: in a tunnel one
	// segment can be longer than the window).
	start, run := len(pts)-1, 0.0
	for start > 0 && run < spurWindowMeters {
		run += HaversineMeters(pts[start-1].Lat, pts[start-1].Lon, pts[start].Lat, pts[start].Lon)
		start--
	}
	for i := start; i < len(pts)-1; i++ {
		q, d := nearestOnSegment(pts[i], pts[i+1], stop)
		if d > spurReachMeters {
			continue
		}
		if i == len(pts)-2 {
			return pts // reached only on the last segment: no spur
		}
		rest := append([]Point{q}, pts[i+1:]...)
		if !outAndBack(rest) {
			continue // a real loop that passes the stop on its way: kept
		}
		// Up to the passing point, then onto the stop itself (at most
		// spurReachMeters away), so the line still ends at its marker.
		out := append(append([]Point(nil), pts[:i+1]...), q)
		if HaversineMeters(q.Lat, q.Lon, stop.Lat, stop.Lon) > 1 {
			out = append(out, stop)
		}
		return out
	}
	return pts
}

// outAndBack reports whether a path goes out to its farthest point and comes
// back along the way it went, within spurTrackMeters (in either direction).
func outAndBack(path []Point) bool {
	far, farD := 0, 0.0
	for i, p := range path {
		if d := HaversineMeters(p.Lat, p.Lon, path[0].Lat, path[0].Lon); d > farD {
			far, farD = i, d
		}
	}
	if farD <= spurTrackMeters {
		return true // a short wiggle at the stop
	}
	out, back := path[:far+1], path[far:]
	return within(back, out, spurTrackMeters) && within(out, back, spurTrackMeters)
}

// within reports whether every point of a, sampled every 25 m along it, is
// within tol metres of the polyline b.
func within(a, b []Point, tol float64) bool {
	for i := 0; i < len(a); i++ {
		samples := []Point{a[i]}
		if i+1 < len(a) {
			n := int(HaversineMeters(a[i].Lat, a[i].Lon, a[i+1].Lat, a[i+1].Lon) / 25)
			for k := 1; k < n; k++ {
				t := float64(k) / float64(n)
				samples = append(samples, Point{a[i].Lat + t*(a[i+1].Lat-a[i].Lat), a[i].Lon + t*(a[i+1].Lon-a[i].Lon)})
			}
		}
		for _, p := range samples {
			best := math.Inf(1)
			for j := 0; j+1 < len(b) && best > tol; j++ {
				_, d := nearestOnSegment(b[j], b[j+1], p)
				best = math.Min(best, d)
			}
			if len(b) == 1 {
				best = HaversineMeters(p.Lat, p.Lon, b[0].Lat, b[0].Lon)
			}
			if best > tol {
				return false
			}
		}
	}
	return true
}

// nearestOnSegment is the point of segment a-b nearest to p, and its distance
// in metres (flat projection: fine over a few hundred metres).
func nearestOnSegment(a, b, p Point) (Point, float64) {
	kx := math.Cos(a.Lat*math.Pi/180) * 111320
	const ky = 110540.0
	bx, by := (b.Lon-a.Lon)*kx, (b.Lat-a.Lat)*ky
	px, py := (p.Lon-a.Lon)*kx, (p.Lat-a.Lat)*ky
	t := 0.0
	if l := bx*bx + by*by; l > 0 {
		t = math.Max(0, math.Min(1, (px*bx+py*by)/l))
	}
	q := Point{a.Lat + t*(b.Lat-a.Lat), a.Lon + t*(b.Lon-a.Lon)}
	return q, math.Hypot(px-t*bx, py-t*by)
}

// TrimNodeSpurs trims a vehicle leg's drawn line at its stops (TrimStopSpurs)
// and shortens its distance to match. Walking legs are left alone: a walk
// may really go back the way it came. Trimming twice changes nothing.
func TrimNodeSpurs(n *domain.IntermodalNode) {
	if n.Polyline == "" || n.Mode == domain.ModeWalk || n.Mode == domain.ModeBike {
		return
	}
	pts := DecodePolyline(n.Polyline, n.PolylinePrecision)
	trimmed := TrimStopSpurs(pts,
		Point{n.Location.Latitude, n.Location.Longitude},
		Point{n.ToLocation.Latitude, n.ToLocation.Longitude})
	if len(trimmed) == len(pts) && trimmed[0] == pts[0] && trimmed[len(pts)-1] == pts[len(pts)-1] {
		return
	}
	n.Polyline = EncodePolyline(trimmed, n.PolylinePrecision)
	if m := int(PathMeters(trimmed)); n.DistanceMeters == 0 || m < n.DistanceMeters {
		n.DistanceMeters = m
	}
}

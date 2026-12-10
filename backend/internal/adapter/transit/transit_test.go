package transit

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nim-sam/tandem/backend/internal/domain"
)

func TestDecodePolyline(t *testing.T) {
	// Reference example from Google's polyline documentation.
	pts := DecodePolyline("_p~iF~ps|U_ulLnnqC_mqNvxq`@", 5)
	want := []Point{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}}
	if len(pts) != len(want) {
		t.Fatalf("got %d points, want %d", len(pts), len(want))
	}
	for i := range want {
		if math.Abs(pts[i].Lat-want[i].Lat) > 1e-5 || math.Abs(pts[i].Lon-want[i].Lon) > 1e-5 {
			t.Errorf("point %d = %+v, want %+v", i, pts[i], want[i])
		}
	}
}

func TestStationNameNormalization(t *testing.T) {
	reg := NewAccessibilityRegistry()
	for _, name := range []string{"McGill", "STATION MCGILL", "Station McGill", "McGill Metro"} {
		if !reg.HasWorkingElevator(name) {
			t.Errorf("%q should match the McGill entry", name)
		}
	}
	if reg.HasWorkingElevator("STATION DE CASTELNAU") {
		t.Error("De Castelnau is not in the elevator list")
	}
}

func TestMotisProviderMapsLegsAndDeduplicates(t *testing.T) {
	leg := func(mode, from, to, agency, short string, start, end time.Time) map[string]any {
		return map[string]any{
			"mode": mode, "from": map[string]any{"name": from, "lat": 45.5, "lon": -73.57},
			"to":       map[string]any{"name": to, "lat": 45.45, "lon": -73.44},
			"duration": int(end.Sub(start).Seconds()), "startTime": start, "endTime": end,
			"agencyId": agency, "routeShortName": short, "wheelchairAccessible": "ACCESSIBLE",
			"distance": 400.0, "legGeometry": map[string]any{"points": "", "precision": 6},
		}
	}
	itinerary := func(start time.Time) map[string]any {
		return map[string]any{
			"startTime": start, "endTime": start.Add(30 * time.Minute), "transfers": 0,
			"legs": []any{
				leg("WALK", "START", "Station McGill", "", "", start, start.Add(5*time.Minute)),
				func() map[string]any {
					l := leg("TRAM", "Station McGill", "Station Du Quartier", "REM", "A1", start.Add(5*time.Minute), start.Add(25*time.Minute))
					l["from"].(map[string]any)["stopCode"] = "S1"
					l["to"].(map[string]any)["stopCode"] = "S9"
					l["intermediateStops"] = []any{map[string]any{"name": "STATION PANAMA", "stopCode": "S5", "arrival": start.Add(15 * time.Minute)}}
					return l
				}(),
				leg("WALK", "Station Du Quartier", "END", "", "", start.Add(25*time.Minute), start.Add(30*time.Minute)),
			},
		}
	}
	t0 := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-agent" {
			t.Errorf("User-Agent not forwarded: %q", r.Header.Get("User-Agent"))
		}
		if r.URL.Query().Get("arriveBy") != "true" {
			t.Errorf("arriveBy not set: %s", r.URL.RawQuery)
		}
		// same line pattern at two departure times -> one candidate
		_ = json.NewEncoder(w).Encode(map[string]any{"itineraries": []any{itinerary(t0), itinerary(t0.Add(10 * time.Minute))}})
	}))
	defer srv.Close()

	routes, err := NewMotisProvider(srv.URL, "test-agent").Plan(context.Background(), PlanRequest{
		Origin: domain.Location{Name: "Campus", Latitude: 45.5, Longitude: -73.57},
		Dest:   domain.Location{Name: "Office", Latitude: 45.45, Longitude: -73.44},
		Time:   t0.Add(time.Hour), ArriveBy: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 1 {
		t.Fatalf("got %d routes, want 1 after de-duplication", len(routes))
	}
	r := routes[0]
	if !r.DepartureTime.Equal(t0.Add(10 * time.Minute)) {
		t.Errorf("arrive-by should keep the latest departure, got %v", r.DepartureTime)
	}
	if got := r.Nodes[1].Mode; got != domain.ModeREM {
		t.Errorf("REM leg mapped to %q", got)
	}
	if r.Nodes[0].StationOrStopName != "Campus" || r.Nodes[2].ToStopName != "Office" {
		t.Errorf("START/END not replaced with place names: %q, %q", r.Nodes[0].StationOrStopName, r.Nodes[2].ToStopName)
	}
	if !r.Nodes[1].VehicleAccessible {
		t.Error("accessible trip not flagged")
	}
	if n := r.Nodes[1]; n.StopCode != "S1" || n.ToStopCode != "S9" || len(n.IntermediateStops) != 1 ||
		n.IntermediateStops[0].Name != "Station Panama" || n.IntermediateStops[0].Code != "S5" || n.StopCount != 2 {
		t.Errorf("stop codes / intermediate stops not mapped: %+v", n)
	}
	if n := r.Nodes[1]; n.LineCode == "" {
		t.Errorf("line code not set: %+v", n.TransitLine)
	}
	if got := r.Nodes[1].Instruction; got != "2 stops to Station Du Quartier" {
		t.Errorf("instruction = %q", got)
	}
}

func TestNamesAreTidied(t *testing.T) {
	if got := tidyName("STATION ÉDOUARD-MONTPETIT"); got != "Station Édouard-Montpetit" {
		t.Errorf("tidyName = %q", got)
	}
	if got := tidyName("Station McGill"); got != "Station McGill" {
		t.Errorf("mixed case must be left alone, got %q", got)
	}
	leg := motisLeg{Mode: "SUBWAY", RouteShortName: "5", RouteLongName: "Ligne 5 - Bleue"}
	if got := lineName(leg); got != "Métro 5 Bleue" {
		t.Errorf("lineName = %q", got)
	}
}

func TestEncodePolylineRoundTrip(t *testing.T) {
	pts := []Point{{45.504812, -73.577201}, {45.5, -73.58}, {45.49, -73.6}}
	for _, prec := range []int{5, 6} {
		got := DecodePolyline(EncodePolyline(pts, prec), prec)
		for i := range pts {
			if HaversineMeters(got[i].Lat, got[i].Lon, pts[i].Lat, pts[i].Lon) > 2 {
				t.Fatalf("precision %d point %d: %v != %v", prec, i, got[i], pts[i])
			}
		}
	}
}

// A line heading east along a street: x metres east of the origin.
func east(m float64) Point { return Point{45.5, -73.6 + m/(111320*math.Cos(45.5*math.Pi/180))} }

func TestTrimStopSpursCutsOvershoot(t *testing.T) {
	// Boards at 0 m, rides to the stop at 1000 m, runs on to 1080 m and back.
	pts := []Point{east(-60), east(0), east(500), east(990), east(1080), east(1000)}
	got := TrimStopSpurs(pts, east(0), east(1000))
	if n := PathMeters(got); n < 990 || n > 1010 {
		t.Fatalf("trimmed length %.0f m, want about 1000 (%v)", n, got)
	}
	if d := HaversineMeters(got[len(got)-1].Lat, got[len(got)-1].Lon, east(1000).Lat, east(1000).Lon); d > 20 {
		t.Fatalf("ends %.0f m from the stop", d)
	}
}

func TestTrimStopSpursKeepsCleanLeg(t *testing.T) {
	pts := []Point{east(0), east(300), east(700), east(1000)}
	if got := TrimStopSpurs(pts, east(0), east(1000)); len(got) != len(pts) || got[0] != pts[0] || got[3] != pts[3] {
		t.Fatalf("clean leg changed: %v", got)
	}
}

// A point d metres east and n metres north of the origin.
func at(e, n float64) Point { return Point{45.5 + n/110540, east(e).Lon} }

func TestTrimStopSpursKeepsLoops(t *testing.T) {
	// A bus that passes its alighting stop, goes round a 400 m block and
	// comes back to it by other streets: a real loop, not a spur.
	pts := []Point{at(0, 0), at(1000, 0), at(1400, 0), at(1400, 400), at(1000, 400), at(1000, 0)}
	if got := TrimStopSpurs(pts, at(0, 0), at(1000, 0)); len(got) != len(pts) {
		t.Fatalf("loop trimmed: %v", got)
	}
}

func TestTrimStopSpursCutsLongTunnelSpur(t *testing.T) {
	// The REM at Édouard-Montpetit: the shape passes the station, runs one
	// straight 1.3 km segment on, and one straight back on the other track.
	pts := []Point{at(-3000, 0), at(-1000, 0), at(0, 0), at(1300, 0), at(1300, 30), at(0, 30), at(0, 0)}
	got := TrimStopSpurs(pts, at(-3000, 0), at(0, 0))
	if n := PathMeters(got); n < 2990 || n > 3010 {
		t.Fatalf("trimmed length %.0f m, want 3000 (%v)", n, got)
	}
}

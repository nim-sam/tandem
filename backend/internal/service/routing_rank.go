package service

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/nim-sam/tandem/backend/internal/adapter/transit"
	"github.com/nim-sam/tandem/backend/internal/domain"
)

// enrich computes everything the provider does not: steps, green-space
// exposure, elevator access, CO2 and totals.
func (s *RoutingService) enrich(r *domain.Route) {
	var walkMeters, greenMeters, co2 float64
	r.TotalDurationMinutes = int(math.Round(r.ArrivalTime.Sub(r.DepartureTime).Minutes()))
	r.TotalDistanceMeters, r.TotalSteps, r.WalkMinutes = 0, 0, 0
	r.IsAccessible = true

	for i := range r.Nodes {
		n := &r.Nodes[i]
		switch n.Mode {
		case domain.ModeWalk:
			n.StepCount = int(float64(n.DistanceMeters) / 0.75) // ~0.75 m per step
			n.ElevatorAvailable = true
			if n.Polyline != "" {
				pts := transit.DecodePolyline(n.Polyline, n.PolylinePrecision)
				lats, lons := make([]float64, len(pts)), make([]float64, len(pts))
				for j, p := range pts {
					lats[j], lons[j] = p.Lat, p.Lon
				}
				n.NatureScore, n.GreenSpaces = s.green.Score(lats, lons)
				n.NatureScore = round2(n.NatureScore)
				if len(n.GreenSpaces) > 0 && n.NatureScore >= 0.2 && !r.IsParkWalk {
					n.Instruction += " (via " + strings.Join(n.GreenSpaces, ", ") + ")"
				}
			}
			walkMeters += float64(n.DistanceMeters)
			greenMeters += float64(n.DistanceMeters) * n.NatureScore
			r.WalkMinutes += n.DurationMinutes
		case domain.ModeMetro:
			from, to := s.elevators.HasWorkingElevator(n.StationOrStopName), s.elevators.HasWorkingElevator(n.ToStopName)
			n.ElevatorAvailable = from && to
			switch {
			case from && to:
				n.AccessibilityNotes = "Elevators at both stations"
			case !from:
				n.AccessibilityNotes = "No elevator at " + n.StationOrStopName
			default:
				n.AccessibilityNotes = "No elevator at " + n.ToStopName
			}
		default:
			n.ElevatorAvailable = n.VehicleAccessible
			if !n.VehicleAccessible {
				n.AccessibilityNotes = "This trip is not marked wheelchair accessible"
			}
		}
		if !n.ElevatorAvailable {
			r.IsAccessible = false
		}
		r.TotalDistanceMeters += n.DistanceMeters
		r.TotalSteps += n.StepCount
		co2 += float64(n.DistanceMeters) / 1000 * domain.TransitModeCO2GramsPerKm[n.Mode]
	}

	if walkMeters > 0 {
		r.NatureScore = round2(greenMeters / walkMeters)
	}
	r.IsNatureFocused = r.NatureScore >= 0.25
	baseline := float64(r.TotalDistanceMeters) / 1000 * domain.BaselineCarCO2GramsPerKm
	r.CO2EmissionsGrams = round2(co2)
	r.CO2SavedGrams = round2(math.Max(0, baseline-co2))
}

func features(r domain.Route, prefs domain.UserPreferences) domain.FeatureVector {
	total := math.Max(1, float64(r.TotalDurationMinutes))
	elapsed := total + float64(r.WaitMinutes) // door to deadline, not just the ride
	modeMinutes := map[domain.TransitMode]float64{}
	for _, n := range r.Nodes {
		modeMinutes[n.Mode] += float64(n.DurationMinutes)
	}
	b2f := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	co2Fraction := 0.0
	if all := r.CO2SavedGrams + r.CO2EmissionsGrams; all > 0 {
		co2Fraction = r.CO2SavedGrams / all
	}
	walk := float64(r.WalkMinutes)
	return domain.FeatureVector{
		domain.FeatDuration:     round3(elapsed / 60),
		domain.FeatTransfers:    round3(float64(r.TransferCount) / 3),
		domain.FeatWalk:         round3(walk / 30),
		domain.FeatOverWalk:     round3(math.Max(0, walk-float64(prefs.MaxWalkingMinutes)) / 15),
		domain.FeatCO2Saved:     round3(co2Fraction),
		domain.FeatNature:       r.NatureScore,
		domain.FeatBus:          round3(modeMinutes[domain.ModeBus] / total),
		domain.FeatMetro:        round3(modeMinutes[domain.ModeMetro] / total),
		domain.FeatREM:          round3(modeMinutes[domain.ModeREM] / total),
		domain.FeatTrain:        round3(modeMinutes[domain.ModeTrain] / total),
		domain.FeatInaccessible: b2f(!r.IsAccessible),
		domain.FeatTight:        b2f(r.IsTight),
	}
}

// rank orders candidates and returns the best with the rest as Alternatives.
func (s *RoutingService) rank(ctx context.Context, userID string, prefs domain.UserPreferences, natureMode bool, pairKey, goal string, candidates []domain.Route) domain.Route {
	prior := domain.PriorWeights(prefs, natureMode)
	vectors := make([]domain.FeatureVector, len(candidates))
	for i := range candidates {
		candidates[i].Features = features(candidates[i], prefs)
		vectors[i] = candidates[i].Features
	}

	result := s.ranker.Rank(ctx, userID, prior, vectors)
	for i := range candidates {
		candidates[i].Score = round2(result.Scores[i])
		candidates[i].RankedBy = result.RankedBy
		candidates[i].Reason = explain(i, vectors, result.Weights)
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })

	// An explicit earlier choice for this commute wins over the ranking.
	if sig, ok := s.repo.GetRouteChoice(pairKey); ok && pairKey != "" {
		for i := range candidates {
			if routeSignature(candidates[i]) == sig {
				picked := candidates[i]
				picked.Reason = "You chose this option"
				candidates = append(append([]domain.Route{picked}, candidates[:i]...), candidates[i+1:]...)
				break
			}
		}
	}
	// A goal set for this commute wins over both: the option with the most
	// steps or the most CO2 saved comes first, among those that fit between
	// the events (or among all of them when none fits).
	if goal == GoalSteps || goal == GoalCO2 {
		value := func(r domain.Route) float64 {
			if goal == GoalSteps {
				return float64(r.TotalSteps)
			}
			return r.CO2SavedGrams
		}
		anyFits := false
		for _, c := range candidates {
			anyFits = anyFits || !c.IsTight
		}
		top := -1
		for i, c := range candidates {
			if anyFits && c.IsTight {
				continue
			}
			if top < 0 || value(c) > value(candidates[top]) {
				top = i
			}
		}
		if top >= 0 {
			picked := candidates[top]
			picked.Reason = map[string]string{GoalSteps: "Most steps on foot", GoalCO2: "Most CO₂ saved"}[goal]
			candidates = append(append([]domain.Route{picked}, candidates[:top]...), candidates[top+1:]...)
		}
	}
	s.mu.Lock()
	if len(s.shown) > 2000 {
		s.shown = map[string]shownSet{}
	}
	set := shownSet{userID: userID, pairKey: pairKey, prior: prior, routes: append([]domain.Route(nil), candidates...)}
	for _, c := range candidates {
		s.shown[c.ID] = set
	}
	s.mu.Unlock()

	best := candidates[0]
	if len(candidates) > 1 {
		best.Alternatives = candidates[1:]
	}
	return best
}

// explain names the two features that most lift candidate i above the average
// of the options it was compared with.
func explain(i int, vectors []domain.FeatureVector, weights domain.FeatureVector) string {
	if len(vectors) < 2 {
		return "Only option found"
	}
	// label when the value is above / below the average of the candidates
	labels := map[string][2]string{
		domain.FeatDuration:     {"slower", "faster"},
		domain.FeatTransfers:    {"more transfers", "fewer transfers"},
		domain.FeatWalk:         {"more walking", "less walking"},
		domain.FeatOverWalk:     {"long walk", "walk within your limit"},
		domain.FeatCO2Saved:     {"lower emissions", "higher emissions"},
		domain.FeatNature:       {"greener walk", "less green"},
		domain.FeatBus:          {"more bus", "less bus"},
		domain.FeatMetro:        {"more metro", "less metro"},
		domain.FeatREM:          {"more REM", "less REM"},
		domain.FeatTrain:        {"more train", "less train"},
		domain.FeatInaccessible: {"not step-free", "step-free"},
		domain.FeatTight:        {"tight timing", "fits your schedule"},
	}
	type contribution struct {
		label string
		value float64
	}
	var parts []contribution
	for name, pair := range labels {
		mean := 0.0
		for _, v := range vectors {
			mean += v[name]
		}
		mean /= float64(len(vectors))
		diff := vectors[i][name] - mean
		c := weights[name] * diff
		if c > 0.03 {
			label := pair[0]
			if diff < 0 {
				label = pair[1]
			}
			parts = append(parts, contribution{label, c})
		}
	}
	if len(parts) == 0 {
		return "Similar to the other options"
	}
	sort.Slice(parts, func(a, b int) bool {
		if parts[a].value != parts[b].value {
			return parts[a].value > parts[b].value
		}
		return parts[a].label < parts[b].label
	})
	if len(parts) > 2 {
		parts = parts[:2]
	}
	out := make([]string, len(parts))
	for j, p := range parts {
		out[j] = p.label
	}
	s := strings.Join(out, ", ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// routeSignature identifies "the same option" across re-plans (IDs change with departure times).
func routeSignature(r domain.Route) string {
	var sb strings.Builder
	if r.IsParkWalk {
		sb.WriteString("park|")
	}
	for _, n := range r.Nodes {
		fmt.Fprintf(&sb, "%s:%s|", n.Mode, n.TransitLine)
	}
	return sb.String()
}

func hasCoordinates(l domain.Location) bool { return l.Latitude != 0 || l.Longitude != 0 }

func isDifferentLocation(loc1, loc2 domain.Location) bool {
	return math.Abs(loc1.Latitude-loc2.Latitude) > 0.001 || math.Abs(loc1.Longitude-loc2.Longitude) > 0.001
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

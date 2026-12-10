package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/nim-sam/tandem/backend/internal/adapter/transit"
	"github.com/nim-sam/tandem/backend/internal/domain"
)

// trip is one commute to plan.
type trip struct {
	origID, destID string // event IDs, or domain.DayStartID / domain.DayEndID
	origin, dest   domain.Location
	when           time.Time  // arrive by this time, or leave at it
	arriveBy       bool       // how `when` is meant
	freeFrom       *time.Time // when the user becomes free at the origin (nil: any time)
	due            *time.Time // when the user is expected at the destination (nil: no deadline)
}

func (s *RoutingService) planCommute(ctx context.Context, userID string, prefs domain.UserPreferences, natureMode bool, trial map[string]bool, t trip) (domain.Route, error) {
	pairKey := commuteKey(t.origID, t.destID)
	// Green routes can be switched for this commute alone.
	if green, ok := s.repo.GetCommuteGreen(pairKey); ok {
		natureMode = green
	}
	if green, ok := trial[pairKey]; ok {
		natureMode = green
	}
	greenRoutes := natureMode // as chosen, before the weather has its say
	req := transit.PlanRequest{Origin: t.origin, Dest: t.dest, Time: t.when, ArriveBy: t.arriveBy, Prefs: prefs}
	candidates, err := s.candidates(ctx, req)
	if err != nil {
		return domain.Route{}, err
	}

	// Weather decides whether outdoor detours make sense at all.
	var weather *domain.Weather
	if s.forecaster != nil {
		if w, err := s.forecaster.At(ctx, t.dest.Latitude, t.dest.Longitude, t.when); err == nil {
			weather = &w
		}
	}
	outdoorsOK := weather == nil || weather.GoodForOutdoors
	if !outdoorsOK {
		natureMode = false
	}

	// "Touch grass" candidate: a walk deliberately routed through a park.
	if natureMode {
		if park, ok := s.parkWalk(ctx, req); ok {
			candidates = append(candidates, park)
		}
	}
	if len(candidates) == 0 {
		return domain.Route{}, errors.New("no itinerary found")
	}

	for i := range candidates {
		c := &candidates[i]
		c.OriginEventID, c.DestinationEventID = t.origID, t.destID
		c.Weather = weather
		c.IsTight = t.due != nil && c.ArrivalTime.After(*t.due)
		// Where service is hourly, the options differ far more in when they
		// run than in how long they take. Count the time spent waiting:
		// an option that arrives two hours early is not a "faster" one.
		wait := c.DepartureTime.Sub(t.when)
		if t.arriveBy {
			wait = t.when.Sub(c.ArrivalTime)
		}
		if wait > 0 {
			c.WaitMinutes = int(wait.Minutes())
		}
		if t.freeFrom != nil {
			c.SlackMinutes = int(c.DepartureTime.Sub(*t.freeFrom).Minutes())
			c.IsTight = c.IsTight || c.DepartureTime.Before(*t.freeFrom)
		}
	}

	goal := s.repo.GetCommuteGoal(pairKey)
	best := s.rank(ctx, userID, prefs, natureMode, pairKey, goal, candidates)
	best.GreenRoutes = greenRoutes
	best.Goal = goal

	// Free time before having to leave: suggest places whose detour fits in
	// it. In bad weather only indoor places are suggested.
	if prefs.AllowThirdPlaceDetours && t.due != nil && best.SlackMinutes >= 10 {
		maxDetour := best.SlackMinutes
		if maxDetour > 30 {
			maxDetour = 30
		}
		best.SuggestedThirdPlaces = s.thirdPlaces.FindNearbyThirdPlaces(t.origin, t.dest, maxDetour, !outdoorsOK, 5)
	}
	return best, nil
}

// parkWalk builds a walking route through the best park between the two
// points. It only applies to trips short enough to walk (<= 2.5 km direct)
// and needs a provider that can route walks. Costs two provider requests,
// cached like any other.
func (s *RoutingService) parkWalk(ctx context.Context, req transit.PlanRequest) (domain.Route, bool) {
	walker, ok := s.primary.(transit.WalkPlanner)
	if !ok {
		return domain.Route{}, false
	}
	o, d := req.Origin, req.Dest
	if transit.HaversineMeters(o.Latitude, o.Longitude, d.Latitude, d.Longitude) > 2500 {
		return domain.Route{}, false
	}
	park, ok := s.green.BestParkBetween(o.Latitude, o.Longitude, d.Latitude, d.Longitude, 0.8)
	if !ok {
		return domain.Route{}, false
	}

	key := fmt.Sprintf("v2/%s/park:%.4f,%.4f>%.4f,%.4f@%d/%v", s.primary.Name(), o.Latitude, o.Longitude, d.Latitude, d.Longitude, req.Time.Unix()/300, req.ArriveBy)
	routes, fetchedAt, hit := s.repo.GetRoutes(key)
	if !hit || !isFresh(fetchedAt, req.Time) {
		routes = nil // an empty answer is saved too: "no park route"
		via := domain.Location{Name: park.Name, Latitude: park.Lat, Longitude: park.Lon}
		first, err1 := walker.PlanWalk(ctx, o, via, req.Time)
		second, err2 := walker.PlanWalk(ctx, via, d, req.Time)
		if err1 == nil && err2 == nil && len(first.Nodes) > 0 && len(second.Nodes) > 0 {
			d1, d2 := first.ArrivalTime.Sub(first.DepartureTime), second.ArrivalTime.Sub(second.DepartureTime)
			start := req.Time
			if req.ArriveBy {
				start = req.Time.Add(-d1 - d2)
			}
			a, b := first.Nodes[0], second.Nodes[0]
			a.ID, a.SequenceIndex, a.NodeType = "leg-0", 0, domain.NodeDeparture
			a.DepartureTime, a.ArrivalTime = start, start.Add(d1)
			a.Instruction = "Walk to " + park.Name
			b.ID, b.SequenceIndex, b.NodeType = "leg-1", 1, domain.NodeArrival
			b.DepartureTime, b.ArrivalTime = start.Add(d1), start.Add(d1+d2)
			b.Instruction = fmt.Sprintf("Walk through %s to %s", park.Name, d.Name)
			routes = []domain.Route{{
				ID:             fmt.Sprintf("park-%d-%d", start.Unix(), start.Add(d1+d2).Unix()),
				OriginLocation: o, DestinationLocation: d,
				DepartureTime: start, ArrivalTime: start.Add(d1 + d2),
				Nodes: []domain.IntermodalNode{a, b}, Source: s.primary.Name(), IsParkWalk: true,
			}}
		} else if err1 != nil || err2 != nil {
			log.Printf("park walk via %s not available: %v %v", park.Name, err1, err2)
		}
		s.repo.SaveRoutes(key, req.Time, routes)
	}
	if len(routes) == 0 {
		return domain.Route{}, false
	}
	route := routes[0]
	route.Nodes = append([]domain.IntermodalNode(nil), route.Nodes...)
	s.enrich(&route)
	route.IsNatureFocused = true
	return route, true
}

// SelectRoute records that the user chose routeID over the alternatives it was
// shown with. The choice sticks for that commute and is sent to the ML agent
// as a training signal.
func (s *RoutingService) SelectRoute(ctx context.Context, routeID string) error {
	s.mu.Lock()
	set, ok := s.shown[routeID]
	s.mu.Unlock()
	if ok && set.pairKey != "" {
		for _, r := range set.routes {
			if r.ID == routeID {
				s.repo.SaveRouteChoice(set.pairKey, routeSignature(r))
				s.repo.SaveCommuteGoal(set.pairKey, "") // picking by hand ends "optimise for…"
			}
		}
	}
	if !ok {
		return fmt.Errorf("unknown route %q (routes expire when the schedule is re-planned)", routeID)
	}

	var chosen domain.FeatureVector
	var rejected []domain.FeatureVector
	for _, r := range set.routes {
		if r.ID == routeID {
			chosen = r.Features
		} else {
			rejected = append(rejected, r.Features)
		}
	}
	if chosen == nil || len(rejected) == 0 {
		return nil // nothing to learn from a single option
	}
	if err := s.ranker.Feedback(ctx, set.userID, set.prior, chosen, rejected); err != nil {
		log.Printf("ml agent feedback not recorded: %v", err)
	}
	return nil
}

// candidates fetches, caches and enriches itineraries from the provider.
func (s *RoutingService) candidates(ctx context.Context, req transit.PlanRequest) ([]domain.Route, error) {
	key := fmt.Sprintf("v2/%s/%.4f,%.4f>%.4f,%.4f@%d/%v/%v", s.primary.Name(),
		req.Origin.Latitude, req.Origin.Longitude, req.Dest.Latitude, req.Dest.Longitude,
		req.Time.Unix()/300, req.ArriveBy, req.Prefs.RequireElevator)

	routes, fetchedAt, hit := s.repo.GetRoutes(key)
	// Itineraries saved before vehicle lines were trimmed at their stops.
	for i := range routes {
		for j := range routes[i].Nodes {
			transit.TrimNodeSpurs(&routes[i].Nodes[j])
		}
	}
	if !hit || !isFresh(fetchedAt, req.Time) {
		fetched, err := s.primary.Plan(ctx, req)
		switch {
		case err == nil:
			routes = fetched
			s.repo.SaveRoutes(key, req.Time, routes)
		case hit:
			// Better an itinerary planned earlier than none (or a made-up one).
			log.Printf("transit provider %q failed (%v); using the route saved %s", s.primary.Name(), err, fetchedAt.Format(time.RFC3339))
		case s.fallback == nil || errors.Is(err, transit.ErrNoItineraries):
			return nil, err
		default:
			log.Printf("transit provider %q failed (%v); using %q", s.primary.Name(), err, s.fallback.Name())
			if routes, err = s.fallback.Plan(ctx, req); err != nil {
				return nil, err
			}
		}
	}

	// Copy so per-request fields never leak into the cache.
	out := make([]domain.Route, len(routes))
	for i, r := range routes {
		r.Nodes = append([]domain.IntermodalNode(nil), r.Nodes...)
		s.enrich(&r)
		out[i] = r
	}
	return out, nil
}

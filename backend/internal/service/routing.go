package service

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/nim-sam/tandem/backend/internal/adapter/places"
	"github.com/nim-sam/tandem/backend/internal/adapter/repository"
	"github.com/nim-sam/tandem/backend/internal/adapter/transit"
	"github.com/nim-sam/tandem/backend/internal/domain"
)

// RoutingService turns a day of calendar events into commutes.
//
// For each pair of consecutive events at different places it:
//  1. asks the transit provider for candidate itineraries that arrive in time
//     (pathfinding is entirely the provider's job),
//  2. enriches each candidate with steps, CO2, green-space and accessibility data,
//  3. has the Ranker order them for this user,
//  4. returns the best one, with the others attached as alternatives.
type RoutingService struct {
	primary     transit.Provider
	fallback    transit.Provider // used when primary fails; may be nil
	repo        *repository.Repository
	thirdPlaces *places.ThirdPlaceCatalog
	green       *places.GreenSpaceIndex
	elevators   *transit.AccessibilityRegistry
	ranker      *Ranker
	forecaster  Forecaster // may be nil

	mu    sync.Mutex
	shown map[string]shownSet // route ID -> the candidate set it was shown in
}

type shownSet struct {
	userID  string
	pairKey string
	prior   domain.FeatureVector
	routes  []domain.Route
}

// Provider responses are saved in the database (the public API is
// rate-limited, and a planned day should open instantly the next time). How
// long a saved answer is trusted depends on when the trip happens: a trip in
// the past cannot change, a trip in the next day is refreshed often because
// of live delays, anything further out only when the timetable might have moved.
const (
	liveTTL     = 15 * time.Minute
	scheduleTTL = 24 * time.Hour
)

func isFresh(fetchedAt, trip time.Time) bool {
	now := time.Now()
	switch {
	case trip.Before(now):
		return true
	case trip.Sub(now) < 24*time.Hour:
		return now.Sub(fetchedAt) < liveTTL
	default:
		return now.Sub(fetchedAt) < scheduleTTL
	}
}

// Forecaster gives the weather at a place and time.
type Forecaster interface {
	At(ctx context.Context, lat, lon float64, t time.Time) (domain.Weather, error)
}

// SetForecaster enables weather-aware planning (no park detours in the rain).
func (s *RoutingService) SetForecaster(f Forecaster) { s.forecaster = f }

func NewRoutingService(
	primary, fallback transit.Provider,
	repo *repository.Repository,
	thirdPlaces *places.ThirdPlaceCatalog,
	green *places.GreenSpaceIndex,
	elevators *transit.AccessibilityRegistry,
	ranker *Ranker,
) *RoutingService {
	return &RoutingService{
		primary: primary, fallback: fallback, repo: repo,
		thirdPlaces: thirdPlaces, green: green, elevators: elevators, ranker: ranker,
		shown: map[string]shownSet{},
	}
}

// ProviderName reports the configured transit provider.
func (s *RoutingService) ProviderName() string { return s.primary.Name() }

// DayEndpoints resolves where a day starts and ends: the choice saved for that
// date, else home. Either may be nil.
func (s *RoutingService) DayEndpoints(prefs domain.UserPreferences, date string) (origin, destination *domain.DayEndpoint) {
	resolve := func(which string) *domain.DayEndpoint {
		if ep, ok := s.repo.GetDayEndpoint(date, which); ok {
			return &ep
		}
		if home := prefs.HomeLocation; home != nil && hasCoordinates(*home) {
			return &domain.DayEndpoint{Location: *home, Category: "home", IsHome: true}
		}
		return nil
	}
	return resolve("origin"), resolve("destination")
}

// SetDayEndpoint makes a day start ("origin") or end ("destination") somewhere
// other than home. The location must already have coordinates.
func (s *RoutingService) SetDayEndpoint(date, which string, ep domain.DayEndpoint) error {
	if which != "origin" && which != "destination" {
		return errors.New(`endpoint must be "origin" or "destination"`)
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return errors.New("date must be YYYY-MM-DD")
	}
	if !hasCoordinates(ep.Location) {
		return errors.New("the location has no coordinates")
	}
	ep.IsHome = false
	s.repo.SaveDayEndpoint(date, which, ep)
	return nil
}

// ResetDayEndpoint puts a day's start or end back to home.
func (s *RoutingService) ResetDayEndpoint(date, which string) {
	s.repo.DeleteDayEndpoint(date, which)
}

// GetDaySchedule builds the day view for one local date: the events, the
// commutes between them, and the trips from where the day starts to the
// first event and from the last event to where the day ends.
func (s *RoutingService) GetDaySchedule(ctx context.Context, userID string, date time.Time) (domain.DaySchedule, error) {
	return s.daySchedule(ctx, userID, date, nil)
}

// PreviewCommuteGreen plans one commute of a day as it would be with green
// routes switched on (or off) for it, without changing anything: the app
// shows the result and lets the user decide.
func (s *RoutingService) PreviewCommuteGreen(ctx context.Context, userID string, date time.Time, origID, destID string, green bool) (domain.Route, error) {
	if origID == "" || destID == "" {
		return domain.Route{}, errors.New("origin_event_id and destination_event_id are required")
	}
	sched, err := s.daySchedule(ctx, userID, date, map[string]bool{commuteKey(origID, destID): green})
	if err != nil {
		return domain.Route{}, err
	}
	for _, c := range sched.Commutes {
		if c.OriginEventID == origID && c.DestinationEventID == destID {
			return c, nil
		}
	}
	return domain.Route{}, errors.New("no such commute on that day")
}

// daySchedule plans a day. `trial` switches green routes for the commutes it
// names, for this call only; a day planned with a trial is not recorded.
func (s *RoutingService) daySchedule(ctx context.Context, userID string, date time.Time, trial map[string]bool) (domain.DaySchedule, error) {
	y, m, d := date.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, date.Location())
	events := s.repo.GetEventsBetween(dayStart, dayStart.AddDate(0, 0, 1))
	dateKey := dayStart.Format("2006-01-02")

	prefs := s.repo.GetUserPreferences(userID)
	natureMode := prefs.PreferNatureRoutes
	origin, destination := s.DayEndpoints(prefs, dateKey)

	// Only events with a resolved location can be routed between.
	var located []domain.Event
	for _, e := range events {
		if hasCoordinates(e.Location) {
			located = append(located, e)
		}
	}

	commutes := []domain.Route{}
	summary := domain.DaySummary{TotalEvents: len(events)}
	touchedGrass := false
	add := func(t trip, to string) {
		if !isDifferentLocation(t.origin, t.dest) {
			return
		}
		route, err := s.planCommute(ctx, userID, prefs, natureMode, trial, t)
		if err != nil {
			log.Printf("routing %s -> %s failed: %v", t.origin.Name, to, err)
			return
		}
		commutes = append(commutes, route)
		summary.TotalCommuteMinutes += route.TotalDurationMinutes
		summary.TotalSteps += route.TotalSteps
		summary.TotalCO2SavedGrams += route.CO2SavedGrams
		if len(route.SuggestedThirdPlaces) > 0 {
			summary.NatureDetourEligible = true
		}
		if route.IsParkWalk || route.NatureScore >= 0.25 {
			touchedGrass = true
		}
	}
	// Arrive `buffer` minutes before an event starts. The route's departure
	// time is then exactly the "time to leave".
	arriveFor := func(e domain.Event) time.Time {
		return e.StartTime.Add(-time.Duration(prefs.DepartureBufferMinutes) * time.Minute)
	}

	if origin != nil && len(located) > 0 {
		first := located[0]
		add(trip{origID: domain.DayStartID, destID: first.ID, origin: origin.Location, dest: first.Location,
			when: arriveFor(first), arriveBy: true, due: &first.StartTime}, first.Title)
	}
	for i := 0; i+1 < len(located); i++ {
		orig, dest := located[i], located[i+1]
		add(trip{origID: orig.ID, destID: dest.ID, origin: orig.Location, dest: dest.Location,
			when: arriveFor(dest), arriveBy: true, freeFrom: &orig.EndTime, due: &dest.StartTime}, dest.Title)
	}
	// The trip back leaves when the last event ends; when it arrives is
	// whatever the route takes.
	if destination != nil && len(located) > 0 {
		last := located[len(located)-1]
		add(trip{origID: last.ID, destID: domain.DayEndID, origin: last.Location, dest: destination.Location,
			when: last.EndTime, freeFrom: &last.EndTime}, destination.Location.Name)
	}
	summary.TotalCO2SavedGrams = round2(summary.TotalCO2SavedGrams)

	// Remember what the day adds up to, for the weekly totals and the streak.
	if trial == nil {
		s.repo.UpdateDayStats(dateKey, func(st *domain.DayStats) {
			st.CommuteMinutes = summary.TotalCommuteMinutes
			st.PlannedSteps = summary.TotalSteps
			st.CO2SavedGrams = summary.TotalCO2SavedGrams
			st.TouchedGrass = touchedGrass
		})
	}

	return domain.DaySchedule{Date: dateKey, Events: events, Commutes: commutes, Summary: summary,
		Origin: origin, Destination: destination}, nil
}

// commuteKey names one commute by the events (or day ends) it joins.
func commuteKey(origID, destID string) string { return origID + ">" + destID }

// SetCommuteGreen switches green routes on or off for one commute only,
// whatever the user's setting says.
func (s *RoutingService) SetCommuteGreen(origID, destID string, green bool) error {
	if origID == "" || destID == "" {
		return errors.New("origin_event_id and destination_event_id are required")
	}
	s.repo.SaveCommuteGreen(commuteKey(origID, destID), green)
	return nil
}

// What one commute can be optimised for, instead of the usual ranking.
const (
	GoalSteps = "steps" // the most walking
	GoalCO2   = "co2"   // the most CO2 saved
)

// SetCommuteGoal makes one commute prefer the option with the most steps or
// the most CO2 saved. An empty goal goes back to the usual ranking.
func (s *RoutingService) SetCommuteGoal(origID, destID, goal string) error {
	if origID == "" || destID == "" {
		return errors.New("origin_event_id and destination_event_id are required")
	}
	if goal != "" && goal != GoalSteps && goal != GoalCO2 {
		return errors.New(`goal must be "steps", "co2" or empty`)
	}
	s.repo.SaveCommuteGoal(commuteKey(origID, destID), goal)
	return nil
}

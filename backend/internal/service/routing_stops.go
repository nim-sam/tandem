package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nim-sam/tandem/backend/internal/adapter/transit"
	"github.com/nim-sam/tandem/backend/internal/domain"
)

// NearbyPlaces lists cafés, restaurants or parks around a point, nearest
// first. category is "cafe", "restaurant" or "nature".
func (s *RoutingService) NearbyPlaces(lat, lon float64, category string, refine []string) ([]domain.NearbyPlace, error) {
	switch category {
	case "cafe", "restaurant":
		return s.thirdPlaces.Near(lat, lon, category, refine, 12), nil
	case "nature":
		return s.green.Near(lat, lon, refine, 12), nil
	}
	return nil, errors.New(`category must be "cafe", "restaurant" or "nature"`)
}

// TopPlacePicks lists the places the user stopped at most often.
func (s *RoutingService) TopPlacePicks() []domain.NearbyPlace { return s.repo.TopPlacePicks(6) }

// AddStop is "I finished early": it puts a stop at `place` into the day,
// right after the event. An event still going on ends now. The stop starts
// when the trip there arrives and ends when the trip to the next event has to
// leave; with nothing after it, it lasts an hour.
func (s *RoutingService) AddStop(ctx context.Context, userID, eventID string, place domain.NearbyPlace) (domain.Event, error) {
	event, ok := s.repo.GetEvent(eventID)
	if !ok {
		return domain.Event{}, errors.New("event not found")
	}
	if place.Name == "" || !hasCoordinates(place.Location) {
		return domain.Event{}, errors.New("the place needs a name and a position")
	}
	now := time.Now().Truncate(time.Minute)
	endedNow := event.StartTime.Before(now) && now.Before(event.EndTime)
	if endedNow {
		event.EndTime = now
	}
	leave := event.EndTime
	if now.After(leave) && now.Format("2006-01-02") == leave.Format("2006-01-02") {
		leave = now // the event is over: the trip starts from now
	}
	prefs := s.repo.GetUserPreferences(userID)
	buffer := time.Duration(prefs.DepartureBufferMinutes) * time.Minute
	// Without a route, the straight line at walking pace.
	walk := func(a, b domain.Location) time.Duration {
		return time.Duration(transit.HaversineMeters(a.Latitude, a.Longitude, b.Latitude, b.Longitude)*12/1000) * time.Minute
	}

	// When the trip to the stop arrives.
	arrive := leave
	if hasCoordinates(event.Location) && isDifferentLocation(event.Location, place.Location) {
		route, err := s.planCommute(ctx, userID, prefs, prefs.PreferNatureRoutes, nil,
			trip{origID: event.ID, destID: "stop", origin: event.Location, dest: place.Location, when: leave})
		if err == nil {
			arrive = route.ArrivalTime
		} else {
			arrive = leave.Add(walk(event.Location, place.Location))
		}
	}
	// The day plans every trip to arrive `buffer` early, so the stop starts that much after arriving.
	start := arrive.Truncate(time.Minute).Add(time.Minute).Add(buffer)
	end := start.Add(time.Hour)

	// What comes next that day, if anything: the stop ends when the trip there has to leave.
	y, m, d := event.StartTime.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, event.StartTime.Location())
	for _, next := range s.repo.GetEventsBetween(dayStart, dayStart.AddDate(0, 0, 1)) {
		if next.ID == event.ID || !hasCoordinates(next.Location) || !next.StartTime.After(event.StartTime) {
			continue
		}
		deadline := next.StartTime.Add(-buffer)
		end = deadline
		if isDifferentLocation(place.Location, next.Location) {
			route, err := s.planCommute(ctx, userID, prefs, prefs.PreferNatureRoutes, nil,
				trip{origID: "stop", destID: next.ID, origin: place.Location, dest: next.Location, when: deadline, arriveBy: true})
			if err == nil {
				end = route.DepartureTime
			} else {
				end = deadline.Add(-walk(place.Location, next.Location))
			}
		}
		end = end.Truncate(time.Minute)
		if stay := int(end.Sub(start).Minutes()); stay < 10 {
			if stay < 0 {
				stay = 0
			}
			return domain.Event{}, fmt.Errorf("there is not enough time to stop at %s before %s: you would have %d minutes there", place.Name, next.Title, stay)
		}
		break
	}

	if endedNow {
		event.UpdatedAt = time.Now()
		s.repo.SaveEvent(event)
	}
	stop := domain.Event{
		ID:          fmt.Sprintf("evt-stop-%d", time.Now().UnixNano()),
		Title:       place.Name,
		Description: place.Kind,
		Location:    domain.Location{Name: place.Name, Address: place.Location.Address, Latitude: place.Location.Latitude, Longitude: place.Location.Longitude},
		StartTime:   start,
		EndTime:     end,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	s.repo.SaveEvent(stop)
	s.repo.RecordPlacePick(place)
	return stop, nil
}

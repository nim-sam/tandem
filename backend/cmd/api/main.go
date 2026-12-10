package main

import (
	"fmt"
	"log"
	"net/http"
	_ "time/tzdata" // containers have no zoneinfo; TZ=America/Toronto must resolve

	"github.com/nim-sam/tandem/backend/internal/adapter/calendar"
	placesAdapter "github.com/nim-sam/tandem/backend/internal/adapter/places"
	"github.com/nim-sam/tandem/backend/internal/adapter/repository"
	"github.com/nim-sam/tandem/backend/internal/adapter/transit"
	"github.com/nim-sam/tandem/backend/internal/adapter/weather"
	"github.com/nim-sam/tandem/backend/internal/config"
	"github.com/nim-sam/tandem/backend/internal/learner"
	"github.com/nim-sam/tandem/backend/internal/service"
	httpTransport "github.com/nim-sam/tandem/backend/internal/transport/http"
)

func main() {
	cfg := config.Load()

	// 1. Adapters
	repo, err := repository.Open(cfg.DataPath)
	if err != nil {
		log.Fatalf("Could not open database: %v", err)
	}
	googleClient := calendar.NewGoogleCalendarAdapter()
	elevators := transit.NewAccessibilityRegistry()
	thirdPlacesCatalog := placesAdapter.NewThirdPlaceCatalog()
	greenSpaces := placesAdapter.NewGreenSpaceIndex()

	// Pathfinding comes from a transit API. The mock is only a fallback so a
	// demo survives a network outage; its routes are labelled source="mock".
	mock := transit.NewMockProvider(elevators)
	var primary, fallback transit.Provider = mock, nil
	var geocoder service.Geocoder
	if cfg.TransitProvider != "mock" {
		motis := transit.NewMotisProvider(cfg.TransitAPIURL, cfg.TransitUserAgent)
		primary, fallback, geocoder = motis, mock, motis
	}

	// 2. Services
	ranker := service.NewRanker(cfg.MLAgentURL)
	if cfg.MLAgentURL == "embedded" {
		l, err := learner.Open(cfg.WeightsPath)
		if err != nil {
			log.Fatalf("Could not load learned weights: %v", err)
		}
		ranker = service.NewEmbeddedRanker(l)
	}
	calendarService := service.NewCalendarService(repo, googleClient, geocoder)
	routingService := service.NewRoutingService(primary, fallback, repo, thirdPlacesCatalog, greenSpaces, elevators, ranker)
	placeService := service.NewPlaceService(repo)
	routingService.SetForecaster(weather.NewClient(cfg.WeatherAPIURL))
	healthService := service.NewHealthService(repo)

	// 3. Initialize HTTP Transport
	server := httpTransport.NewServer(
		calendarService,
		routingService,
		placeService,
		healthService,
		ranker,
		repo,
	)

	addr := fmt.Sprintf(":%s", cfg.Port)
	log.Printf("==================================================")
	log.Printf(" Tandem backend starting                          ")
	log.Printf(" Listening on http://localhost%s               ", addr)
	log.Printf(" Environment: %s                                  ", cfg.Environment)
	log.Printf(" Transit provider: %s (%d green spaces loaded)", primary.Name(), greenSpaces.Len())
	log.Printf(" Data: %s | %d third places | elevators from STM feed %s", cfg.DataPath, thirdPlacesCatalog.Len(), elevators.FeedVersion)
	log.Printf(" ML Agent URL: %s (optional; \"embedded\" learns in-process)", cfg.MLAgentURL)
	log.Printf("==================================================")

	if err := http.ListenAndServe(addr, server); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}

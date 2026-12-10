// Command server runs the satellite operations demo API.
//
// Configuration (environment variables):
//
//	ADDR           listen address                       (default :8080)
//	TLE_SOURCE     "demo" or "celestrak"                (default demo)
//	CELESTRAK_URL  CelesTrak query URL                  (default STRIX name query)
//	CORS_ORIGIN    allowed browser origin for dev       (default http://localhost:5173)
//	STATIC_DIR     serve a built frontend from here     (default: disabled)
//	SEED_PLAN      create a demo draft plan at startup  (default true)
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/interface/httpapi"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Composition root: the only place that knows about concrete adapters.
	var sats usecase.SatelliteRepository = repository.NewDemoAt(time.Now())
	if env("TLE_SOURCE", "demo") == "celestrak" {
		sats = repository.NewCelesTrak(os.Getenv("CELESTRAK_URL"), 6*time.Hour, repository.NewDemoAt(time.Now()), log)
		log.Info("using CelesTrak TLE source")
	}
	svc := usecase.NewService(sats, repository.NewDemoStations(), propagator.SGP4{})
	planner := usecase.NewPlanner(svc, repository.NewDemoTargets(), repository.NewPlans(),
		controlsystem.NewSimulated(time.Now), domain.DefaultLimits())
	if env("SEED_PLAN", "true") == "true" {
		if err := seedDemoPlan(ctx, planner); err != nil {
			log.Warn("could not seed demo plan", "err", err)
		}
	}

	srv := &http.Server{
		Addr: env("ADDR", ":8080"),
		Handler: httpapi.NewRouter(svc, planner, log, httpapi.Config{
			AllowedOrigin: env("CORS_ORIGIN", "http://localhost:5173"),
			StaticDir:     os.Getenv("STATIC_DIR"),
		}),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

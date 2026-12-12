// Command server runs the satellite operations demo API.
//
// Configuration (environment variables):
//
//	ADDR           listen address                       (default :8080)
//	TLE_SOURCE     "celestrak" or "demo"                (default celestrak; falls back to demo if unreachable)
//	CELESTRAK_URL  CelesTrak query URL                  (default STRIX name query)
//	CORS_ORIGIN    allowed browser origin for dev       (default http://localhost:5173)
//	STATIC_DIR     serve a built frontend from here     (default: disabled)
//	SEED_PLAN      seed a registered plan and a draft   (default true)
//	SIM_SPEED      simulation clock acceleration        (default 1 = real time)
//	SIM_UPLINK_FAIL_RATE   chance an uplink pass fails   (default 0.05)
//	SIM_PAYLOAD_FAIL_RATE  chance an acquisition fails   (default 0.03)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/interface/httpapi"
	"github.com/crabxmz/stallite_practice/backend/internal/simclock"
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
	clock := simclock.New(envFloat("SIM_SPEED", 1))
	if clock.Speed() != 1 {
		log.Info("simulation clock accelerated", "speed", clock.Speed())
	}
	var sats usecase.SatelliteRepository
	source := func() string { return "demo" }
	switch src := env("TLE_SOURCE", "celestrak"); src {
	case "celestrak":
		ct := repository.NewCelesTrak(os.Getenv("CELESTRAK_URL"), 6*time.Hour, repository.NewDemoAt(time.Now()), log)
		sats, source = ct, ct.Source
		log.Info("using CelesTrak TLE source (demo constellation if unreachable)")
	case "demo":
		sats = repository.NewDemoAt(time.Now())
	default:
		return fmt.Errorf("TLE_SOURCE must be celestrak or demo, got %q", src)
	}
	svc := usecase.NewService(sats, repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock.Now))
	outages := repository.NewOutages()
	control := controlsystem.NewSimulated(controlsystem.Config{
		Now:             clock.Now,
		UplinkFailRate:  envFloat("SIM_UPLINK_FAIL_RATE", 0.05),
		PayloadFailRate: envFloat("SIM_PAYLOAD_FAIL_RATE", 0.03),
		Outages:         outages,
	})
	planner := usecase.NewPlanner(svc, repository.NewDemoTargets(), repository.NewPlans(), control, outages, domain.DefaultLimits())
	if env("SEED_PLAN", "true") == "true" {
		if err := seedDemoPlans(ctx, planner, clock.Now()); err != nil {
			log.Warn("could not seed demo plan", "err", err)
		}
	}

	srv := &http.Server{
		Addr: env("ADDR", ":8080"),
		Handler: httpapi.NewRouter(svc, planner, log, httpapi.Config{
			AllowedOrigin: env("CORS_ORIGIN", "http://localhost:5173"),
			Now:           clock.Now,
			ClockSpeed:    clock.Speed(),
			DataSource:    source,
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

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

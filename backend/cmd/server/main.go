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
	"strings"
	"sync/atomic"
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
	faults := repository.NewFaults()
	limits := domain.DefaultLimits()
	control := controlsystem.NewSimulated(controlsystem.Config{
		Now:             clock.Now,
		UplinkFailRate:  envFloat("SIM_UPLINK_FAIL_RATE", 0.05),
		PayloadFailRate: envFloat("SIM_PAYLOAD_FAIL_RATE", 0.03),
		Faults:          faults,
		Limits:          limits,
	})
	planner := usecase.NewPlanner(svc, repository.NewDemoTargets(), repository.NewPlans(), control, faults, limits)

	// Serve immediately; seed in the background. Liveness (/healthz) is
	// green at once, and readiness (/readyz) turns green once orbit data is
	// loaded and plans are seeded. Startup no longer waits for CelesTrak.
	var ready atomic.Bool
	go func() {
		defer ready.Store(true)
		if env("SEED_PLAN", "true") == "true" {
			if err := seedDemoPlans(ctx, planner, clock.Now()); err != nil {
				log.Warn("could not seed demo plan", "err", err)
			}
		}
		log.Info("ready")
	}()

	// Background monitor: raise alerts and settle in-flight registrations
	// even when nobody has a browser open.
	go monitor(ctx, log, planner, ready.Load)

	var auth *httpapi.Auth
	if env("AUTH", "on") != "off" {
		auth = httpapi.NewAuth(parseAccounts(env("OPERATOR_ACCOUNTS", "alice:alice,bob:bob,carol:carol,dave:dave,ops:ops")), time.Now)
		log.Info("operator sign-in required for changes", "accounts", auth.Users())
	} else {
		log.Warn("AUTH=off: operator identity is taken from the X-Operator header (development only)")
	}

	srv := &http.Server{
		Addr: env("ADDR", ":8080"),
		Handler: httpapi.NewRouter(svc, planner, log, httpapi.Config{
			AllowedOrigin: env("CORS_ORIGIN", "http://localhost:5173"),
			Now:           clock.Now,
			ClockSpeed:    clock.Speed(),
			DataSource:    source,
			StaticDir:     os.Getenv("STATIC_DIR"),
			Auth:          auth,
			Ready:         ready.Load,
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

// monitor runs the background checks every few seconds.
func monitor(ctx context.Context, log *slog.Logger, p *usecase.Planner, ready func() bool) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !ready() {
			continue
		}
		if n, err := p.ReconcileRegistrations(ctx); err != nil {
			log.Warn("registration reconciliation failed", "err", err)
		} else if n > 0 {
			log.Info("registrations reconciled", "count", n)
		}
		alerts, err := p.ScanAlerts(ctx)
		if err != nil {
			log.Warn("alert scan failed", "err", err)
		}
		for _, a := range alerts {
			lvl := slog.LevelWarn
			if a.Severity == domain.SeverityError {
				lvl = slog.LevelError
			}
			// A production deployment would route these to the paging system.
			log.Log(ctx, lvl, "ALERT", "plan", a.PlanID, "code", a.Code, "fault", a.FaultID, "message", a.Message)
		}
	}
}

func parseAccounts(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		if u, p, ok := strings.Cut(strings.TrimSpace(part), ":"); ok && u != "" {
			out[u] = p
		}
	}
	return out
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

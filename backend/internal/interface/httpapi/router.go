package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

// Config configures the HTTP layer.
type Config struct {
	// AllowedOrigin enables CORS for one origin, e.g. http://localhost:5173.
	// Leave it empty when the frontend is served from the same origin.
	AllowedOrigin string
	// StaticDir, if set, serves a built single-page app from this directory.
	StaticDir string
	// RequestTimeout bounds the work done for one API request.
	RequestTimeout time.Duration
	Now            func() time.Time
	// ClockSpeed is the simulation acceleration factor reported to clients.
	ClockSpeed float64
	// DataSource names the orbit data source shown in the UI.
	DataSource func() string
	// Auth, when set, requires a signed-in operator for every change.
	Auth *Auth
	// Ready reports whether the service has finished starting (readiness).
	Ready func() bool
}

// NewRouter builds the HTTP handler with all routes and middleware. The
// planning routes are registered only when planner is non-nil.
func NewRouter(svc Tracker, planner PlanningService, log *slog.Logger, cfg Config) http.Handler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = 15 * time.Second
	}
	if cfg.ClockSpeed == 0 {
		cfg.ClockSpeed = 1
	}
	if cfg.DataSource == nil {
		cfg.DataSource = func() string { return "demo" }
	}
	h := &handlers{svc: svc, log: log, now: cfg.Now, speed: cfg.ClockSpeed, source: cfg.DataSource}

	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/healthz", h.health)
	api.HandleFunc("GET /api/v1/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if cfg.Ready != nil && !cfg.Ready() {
			writeError(w, http.StatusServiceUnavailable, "starting", "loading orbit data and seeding plans")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	sess := &sessionHandlers{auth: cfg.Auth}
	api.HandleFunc("POST /api/v1/session", sess.create)
	api.HandleFunc("GET /api/v1/session", sess.get)
	api.HandleFunc("DELETE /api/v1/session", sess.remove)
	api.HandleFunc("GET /api/v1/clock", h.clock)
	api.HandleFunc("GET /api/v1/satellites", h.listSatellites)
	api.HandleFunc("GET /api/v1/satellites/{id}", h.getSatellite)
	api.HandleFunc("GET /api/v1/satellites/{id}/groundtrack", h.groundTrack)
	api.HandleFunc("GET /api/v1/groundstations", h.listStations)
	api.HandleFunc("GET /api/v1/passes", h.passes)
	if planner != nil {
		p := &planHandlers{handlers: h, svc: planner}
		api.HandleFunc("GET /api/v1/targets", p.targets)
		api.HandleFunc("POST /api/v1/targets", p.createOrder)
		api.HandleFunc("GET /api/v1/limits", p.limits)
		api.HandleFunc("GET /api/v1/opportunities", p.opportunities)
		api.HandleFunc("GET /api/v1/plans", p.list)
		api.HandleFunc("POST /api/v1/plans", p.create)
		api.HandleFunc("GET /api/v1/plans/{id}", p.get)
		api.HandleFunc("POST /api/v1/plans/{id}/activities", p.addActivities)
		api.HandleFunc("PATCH /api/v1/plans/{id}/activities/{aid}", p.moveActivity)
		api.HandleFunc("DELETE /api/v1/plans/{id}/activities/{aid}", p.deleteActivity)
		api.HandleFunc("POST /api/v1/plans/{id}/proposals/contacts", p.proposeContacts)
		api.HandleFunc("GET /api/v1/plans/{id}/execution", p.execution)
		api.HandleFunc("GET /api/v1/outages", p.listOutages)
		api.HandleFunc("POST /api/v1/outages", p.addOutage)
		api.HandleFunc("DELETE /api/v1/outages/{oid}", p.removeOutage)
		api.HandleFunc("POST /api/v1/satellites/{id}/orbit-update", p.orbitUpdate)
		api.HandleFunc("POST /api/v1/plans/{id}/approve", p.approve)
		api.HandleFunc("POST /api/v1/plans/{id}/register", p.register)
		api.HandleFunc("POST /api/v1/plans/{id}/revisions", p.revise)
		api.HandleFunc("GET /api/v1/plans/{id}/diff", p.diff)
		api.HandleFunc("GET /api/v1/plans/{id}/commands", p.commands)
		api.HandleFunc("GET /api/v1/faults/catalog", p.faultCatalog)
		api.HandleFunc("GET /api/v1/faults", p.listFaults)
		api.HandleFunc("POST /api/v1/faults", p.injectFault)
		api.HandleFunc("POST /api/v1/faults/{fid}/resolve", p.resolveFault)
		api.HandleFunc("GET /api/v1/spacecraft", p.spacecraft)
		api.HandleFunc("GET /api/v1/alerts", p.alerts)
		api.HandleFunc("POST /api/v1/alerts/{aid}/ack", p.ackAlert)
	}
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})

	root := http.NewServeMux()
	root.Handle("/api/", withTimeout(cfg.RequestTimeout, authenticate(cfg.Auth, api)))
	if cfg.StaticDir != "" {
		root.Handle("/", spa(cfg.StaticDir))
	}

	return recoverer(log, logger(log, cors(cfg.AllowedOrigin, root)))
}

func withTimeout(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func cors(origin string, next http.Handler) http.Handler {
	if origin == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Operator")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logger(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "dur", time.Since(start).Round(time.Microsecond))
		}
	})
}

func recoverer(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Error("panic", "value", v, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// spa serves files from dir and falls back to index.html so that
// client-side routes work.
func spa(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		fs.ServeHTTP(w, r)
	})
}

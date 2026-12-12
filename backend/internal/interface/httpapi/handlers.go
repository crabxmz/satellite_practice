// Package httpapi exposes the use cases as a JSON REST API.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Tracker is the subset of the application service used by the handlers.
// Depending on an interface keeps the delivery layer testable on its own.
type Tracker interface {
	FleetStatus(ctx context.Context) ([]usecase.SatelliteStatus, error)
	Satellite(ctx context.Context, noradID int) (usecase.SatelliteStatus, error)
	GroundTrack(ctx context.Context, req usecase.TrackRequest) ([]domain.State, error)
	GroundStations(ctx context.Context) ([]domain.GroundStation, error)
	PredictPasses(ctx context.Context, req usecase.PassRequest) ([]domain.Pass, error)
}

type handlers struct {
	svc    Tracker
	log    *slog.Logger
	now    func() time.Time
	speed  float64
	source func() string
}

// clock reports the server's (possibly accelerated) time so that every
// client renders "now" identically, whatever its own clock says.
func (h *handlers) clock(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"now": h.now().UTC(), "speed": h.speed, "dataSource": h.source()})
}

func (h *handlers) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handlers) listSatellites(w http.ResponseWriter, r *http.Request) {
	fleet, err := h.svc.FleetStatus(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]satelliteDTO, len(fleet))
	for i, s := range fleet {
		out[i] = toSatellite(s)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) getSatellite(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	s, err := h.svc.Satellite(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toSatellite(s))
}

// groundTrack: GET /api/v1/satellites/{id}/groundtrack?start=RFC3339&duration=3h&step=30s
func (h *handlers) groundTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	q := query{r: r, now: h.now}
	req := usecase.TrackRequest{
		NoradID:  id,
		Start:    q.time("start"),
		Duration: q.duration("duration", 3*time.Hour),
		Step:     q.duration("step", 30*time.Second),
	}
	if q.err != nil {
		h.badRequest(w, q.err.Error())
		return
	}
	track, err := h.svc.GroundTrack(r.Context(), req)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	pts := make([]positionDTO, len(track))
	for i, s := range track {
		pts[i] = toPosition(s)
		pts[i].SpeedKmS = 0 // keep track payloads small
	}
	writeJSON(w, http.StatusOK, trackDTO{NoradID: id, Start: req.Start.UTC().Truncate(time.Second), StepSeconds: req.Step.Seconds(), Points: pts})
}

func (h *handlers) listStations(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.GroundStations(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]stationDTO, len(list))
	for i, s := range list {
		out[i] = toStation(s)
	}
	writeJSON(w, http.StatusOK, out)
}

// passes: GET /api/v1/passes?start=RFC3339&duration=24h&satellite=99001&station=tky
func (h *handlers) passes(w http.ResponseWriter, r *http.Request) {
	q := query{r: r, now: h.now}
	req := usecase.PassRequest{
		Start:     q.time("start"),
		Duration:  q.duration("duration", 24*time.Hour),
		NoradID:   q.int("satellite"),
		StationID: r.URL.Query().Get("station"),
	}
	if q.err != nil {
		h.badRequest(w, q.err.Error())
		return
	}
	passes, err := h.svc.PredictPasses(r.Context(), req)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	start := req.Start.UTC().Truncate(time.Second)
	out := passesDTO{Start: start, End: start.Add(req.Duration), Passes: make([]passDTO, len(passes))}
	for i, p := range passes {
		out.Passes[i] = toPass(p)
	}
	writeJSON(w, http.StatusOK, out)
}

// --- helpers -----------------------------------------------------------------

func (h *handlers) pathID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		h.badRequest(w, "satellite id must be a positive NORAD catalog number")
		return 0, false
	}
	return id, true
}

func (h *handlers) badRequest(w http.ResponseWriter, msg string) {
	writeError(w, http.StatusBadRequest, "bad_request", msg)
}

// fail maps application errors to HTTP status codes.
func (h *handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case usecase.IsValidation(err):
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "timeout", "request took too long")
	case errors.Is(err, context.Canceled):
		// The client went away; there is nobody to answer.
	case errors.Is(err, domain.ErrPropagation):
		h.log.Warn("propagation error", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusUnprocessableEntity, "propagation_failed", err.Error())
	default:
		h.log.Error("request failed", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	var e errorDTO
	e.Error.Code, e.Error.Message = code, msg
	writeJSON(w, status, e)
}

// query parses query parameters and keeps the first error.
type query struct {
	r   *http.Request
	now func() time.Time
	err error
}

func (q *query) time(key string) time.Time {
	v := q.r.URL.Query().Get(key)
	if v == "" {
		return q.now().UTC()
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil && q.err == nil {
		q.err = errors.New(key + " must be an RFC 3339 timestamp, e.g. 2026-11-29T12:00:00Z")
	}
	return t
}

func (q *query) duration(key string, def time.Duration) time.Duration {
	v := q.r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil && q.err == nil {
		q.err = errors.New(key + " must be a duration such as 90m, 3h or 30s")
	}
	return d
}

func (q *query) int(key string) int {
	v := q.r.URL.Query().Get(key)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if (err != nil || n <= 0) && q.err == nil {
		q.err = errors.New(key + " must be a positive integer")
	}
	return n
}

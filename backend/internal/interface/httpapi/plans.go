package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// PlanningService is the subset of the planner used by the handlers.
type PlanningService interface {
	Targets(ctx context.Context) ([]domain.Target, error)
	OrderBook(ctx context.Context) ([]usecase.Order, error)
	CreateOrder(ctx context.Context, actor string, r usecase.OrderRequest) (domain.Target, error)
	Limits() domain.SpacecraftLimits
	Opportunities(ctx context.Context, targetID string, start time.Time, d time.Duration) ([]usecase.Opportunity, error)
	ListPlans(ctx context.Context) ([]domain.Plan, error)
	GetPlan(ctx context.Context, id string) (usecase.PlanView, error)
	CreatePlan(ctx context.Context, actor, name string, start time.Time, d time.Duration) (usecase.PlanView, error)
	AddActivities(ctx context.Context, actor, planID string, version int, items []usecase.NewActivity) (usecase.PlanView, error)
	MoveActivity(ctx context.Context, actor, planID string, version int, activityID string, start, end time.Time) (usecase.PlanView, error)
	DeleteActivity(ctx context.Context, actor, planID string, version int, activityID string) (usecase.PlanView, error)
	ProposeContacts(ctx context.Context, planID string) ([]usecase.Proposal, error)
	Execution(ctx context.Context, planID string) (usecase.ExecutionView, error)
	Outages(ctx context.Context) ([]domain.Outage, error)
	AddOutage(ctx context.Context, actor, stationID string, from, to time.Time, reason string) (domain.Outage, error)
	RemoveOutage(ctx context.Context, actor, id string) error
	ApplyOrbitUpdate(ctx context.Context, actor string, satID int, shiftSec float64) (domain.Satellite, error)
	Faults(ctx context.Context) ([]domain.Fault, error)
	InjectFault(ctx context.Context, actor string, req usecase.FaultRequest) (domain.Fault, error)
	ResolveFault(ctx context.Context, actor, id string) (domain.Fault, error)
	Spacecraft(ctx context.Context) ([]domain.SpacecraftState, error)
	Alerts(afterID int) []usecase.Alert
	AckAlert(actor string, id int) (usecase.Alert, error)
	Approve(ctx context.Context, actor, planID string, version int) (usecase.PlanView, error)
	Register(ctx context.Context, actor, planID string, version int) (usecase.PlanView, error)
	Revise(ctx context.Context, actor, planID string) (usecase.PlanView, error)
	Diff(ctx context.Context, planID string) (string, []domain.Change, error)
	Commands(ctx context.Context, planID string) ([]domain.Command, string, bool, error)
}

type planHandlers struct {
	*handlers
	svc PlanningService
}

func (h *planHandlers) targets(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.OrderBook(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]targetDTO, len(list))
	for i, o := range list {
		out[i] = toTarget(o.Target)
		out[i].Plans = make([]orderPlanDTO, len(o.Plans))
		for k, p := range o.Plans {
			out[i].Plans[k] = orderPlanDTO{PlanID: p.PlanID, Name: p.Name, Revision: p.Revision, Status: string(p.Status), Acquisitions: p.Acquisitions, First: p.First}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type createOrderReq struct {
	Name     string  `json:"name"`
	Customer string  `json:"customer"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Priority int     `json:"priority"`
	Mode     string  `json:"mode"`
}

func (h *planHandlers) createOrder(w http.ResponseWriter, r *http.Request) {
	var req createOrderReq
	if !h.decode(w, r, &req) {
		return
	}
	t, err := h.svc.CreateOrder(r.Context(), operator(r), usecase.OrderRequest{
		Name: req.Name, Customer: req.Customer, LatDeg: req.Lat, LonDeg: req.Lon, Priority: req.Priority, Mode: domain.ImagingMode(req.Mode),
	})
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	dto := toTarget(t)
	dto.Plans = []orderPlanDTO{}
	writeJSON(w, http.StatusCreated, dto)
}

func (h *planHandlers) limits(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toLimits(h.svc.Limits()))
}

// GET /api/v1/opportunities?target=ORD-101&start=...&duration=24h
func (h *planHandlers) opportunities(w http.ResponseWriter, r *http.Request) {
	q := query{r: r, now: h.now}
	start, d := q.time("start"), q.duration("duration", 24*time.Hour)
	if q.err != nil {
		h.badRequest(w, q.err.Error())
		return
	}
	target := r.URL.Query().Get("target")
	if target == "" {
		h.badRequest(w, "target is required")
		return
	}
	opps, err := h.svc.Opportunities(r.Context(), target, start, d)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]opportunityDTO, len(opps))
	for i, o := range opps {
		out[i] = toOpportunity(o)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) list(w http.ResponseWriter, r *http.Request) {
	plans, err := h.svc.ListPlans(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]planSummaryDTO, len(plans))
	for i, p := range plans {
		out[i] = toPlanSummary(p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) get(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.GetPlan(r.Context(), r.PathValue("id"))
	h.respondView(w, r, v, err, http.StatusOK)
}

type createPlanReq struct {
	Name          string    `json:"name"`
	Start         time.Time `json:"start"`
	DurationHours float64   `json:"durationHours"`
}

func (h *planHandlers) create(w http.ResponseWriter, r *http.Request) {
	var req createPlanReq
	if !h.decode(w, r, &req) {
		return
	}
	if req.Start.IsZero() {
		req.Start = h.now()
	}
	d := time.Duration(req.DurationHours * float64(time.Hour))
	v, err := h.svc.CreatePlan(r.Context(), operator(r), req.Name, req.Start, d)
	h.respondView(w, r, v, err, http.StatusCreated)
}

type activityReq struct {
	// ID is accepted so clients can post proposals back unchanged; the
	// server always assigns new IDs.
	ID          string    `json:"id,omitempty"`
	Type        string    `json:"type"`
	SatelliteID int       `json:"satelliteId"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	TargetID    string    `json:"targetId,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	StationID   string    `json:"stationId,omitempty"`
}

type addActivitiesReq struct {
	Version    int           `json:"version"`
	Activities []activityReq `json:"activities"`
}

func (h *planHandlers) addActivities(w http.ResponseWriter, r *http.Request) {
	var req addActivitiesReq
	if !h.decode(w, r, &req) {
		return
	}
	items := make([]usecase.NewActivity, len(req.Activities))
	for i, a := range req.Activities {
		items[i] = usecase.NewActivity{
			Type: domain.ActivityType(a.Type), SatelliteID: a.SatelliteID, Start: a.Start, End: a.End,
			TargetID: a.TargetID, Mode: domain.ImagingMode(a.Mode), StationID: a.StationID,
		}
	}
	v, err := h.svc.AddActivities(r.Context(), operator(r), r.PathValue("id"), req.Version, items)
	h.respondView(w, r, v, err, http.StatusOK)
}

type moveReq struct {
	Version int       `json:"version"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
}

func (h *planHandlers) moveActivity(w http.ResponseWriter, r *http.Request) {
	var req moveReq
	if !h.decode(w, r, &req) {
		return
	}
	v, err := h.svc.MoveActivity(r.Context(), operator(r), r.PathValue("id"), req.Version, r.PathValue("aid"), req.Start, req.End)
	h.respondView(w, r, v, err, http.StatusOK)
}

func (h *planHandlers) deleteActivity(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.Atoi(r.URL.Query().Get("version"))
	if err != nil {
		h.badRequest(w, "version query parameter is required")
		return
	}
	v, err := h.svc.DeleteActivity(r.Context(), operator(r), r.PathValue("id"), version, r.PathValue("aid"))
	h.respondView(w, r, v, err, http.StatusOK)
}

func (h *planHandlers) proposeContacts(w http.ResponseWriter, r *http.Request) {
	props, err := h.svc.ProposeContacts(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]proposalDTO, len(props))
	for i, p := range props {
		out[i] = proposalDTO{Activity: toActivity(p.Activity), Reason: p.Reason}
	}
	writeJSON(w, http.StatusOK, out)
}

type versionReq struct {
	Version int `json:"version"`
}

func (h *planHandlers) approve(w http.ResponseWriter, r *http.Request) {
	var req versionReq
	if !h.decode(w, r, &req) {
		return
	}
	v, err := h.svc.Approve(r.Context(), operator(r), r.PathValue("id"), req.Version)
	h.respondView(w, r, v, err, http.StatusOK)
}

func (h *planHandlers) register(w http.ResponseWriter, r *http.Request) {
	var req versionReq
	if !h.decode(w, r, &req) {
		return
	}
	v, err := h.svc.Register(r.Context(), operator(r), r.PathValue("id"), req.Version)
	if errors.Is(err, domain.ErrRegistrationQueued) && v.Plan.ID != "" {
		// Accepted for processing: recorded in the outbox, the control
		// system will get it when it is reachable again.
		writeJSON(w, http.StatusAccepted, toPlanView(v))
		return
	}
	h.respondView(w, r, v, err, http.StatusOK)
}

func (h *planHandlers) revise(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Revise(r.Context(), operator(r), r.PathValue("id"))
	h.respondView(w, r, v, err, http.StatusCreated)
}

func (h *planHandlers) diff(w http.ResponseWriter, r *http.Request) {
	parent, changes, err := h.svc.Diff(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := diffDTO{ParentID: parent, Changes: make([]changeDTO, len(changes))}
	for i, c := range changes {
		out.Changes[i] = toChange(c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) commands(w http.ResponseWriter, r *http.Request) {
	cmds, sum, preview, err := h.svc.Commands(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := commandsDTO{Checksum: sum, Preview: preview, Commands: make([]commandDTO, len(cmds))}
	for i, c := range cmds {
		out.Commands[i] = toCommand(c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) execution(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Execution(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toExecution(v))
}

func (h *planHandlers) listOutages(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Outages(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]outageDTO, len(list))
	for i, o := range list {
		out[i] = toOutage(o)
	}
	writeJSON(w, http.StatusOK, out)
}

type outageReq struct {
	StationID string    `json:"stationId"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Reason    string    `json:"reason"`
}

func (h *planHandlers) addOutage(w http.ResponseWriter, r *http.Request) {
	var req outageReq
	if !h.decode(w, r, &req) {
		return
	}
	o, err := h.svc.AddOutage(r.Context(), operator(r), req.StationID, req.From, req.To, req.Reason)
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toOutage(o))
}

func (h *planHandlers) removeOutage(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.RemoveOutage(r.Context(), operator(r), r.PathValue("oid")); err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

type orbitUpdateReq struct {
	AlongTrackShiftSec float64 `json:"alongTrackShiftSec"`
}

func (h *planHandlers) orbitUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	var req orbitUpdateReq
	if !h.decode(w, r, &req) {
		return
	}
	sat, err := h.svc.ApplyOrbitUpdate(r.Context(), operator(r), id, req.AlongTrackShiftSec)
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"noradId": sat.NoradID, "line1": sat.TLE.Line1, "line2": sat.TLE.Line2})
}

// --- helpers -------------------------------------------------------------------

func (h *planHandlers) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		h.badRequest(w, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (h *planHandlers) respondView(w http.ResponseWriter, r *http.Request, v usecase.PlanView, err error, status int) {
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, status, toPlanView(v))
}

// failPlan extends the generic error mapping with planning-specific cases.
// Every code tells the UI how to react: 409 → reload, 403 → ask someone
// else, 422 → show the blocking issues.
func (h *planHandlers) failPlan(w http.ResponseWriter, r *http.Request, err error) {
	var blocked *domain.ApprovalBlockedError
	var regBlocked *domain.RegistrationBlockedError
	switch {
	case errors.Is(err, domain.ErrRegistrationWindowClosed):
		writeError(w, http.StatusConflict, "registration_window_closed", err.Error())
	case errors.Is(err, domain.ErrScheduleConflict):
		writeError(w, http.StatusConflict, "schedule_conflict", err.Error())
	case errors.Is(err, domain.ErrControlSystemUnavailable), errors.Is(err, domain.ErrRegistrationQueued):
		writeError(w, http.StatusServiceUnavailable, "control_system_unavailable", err.Error())
	case errors.Is(err, domain.ErrRegistrationRejected):
		writeError(w, http.StatusUnprocessableEntity, "registration_rejected", err.Error())
	case errors.As(err, &regBlocked):
		writeJSON(w, http.StatusUnprocessableEntity, approvalBlockedDTO{
			Error:  errorBody{Code: "registration_blocked", Message: err.Error()},
			Issues: toIssues(regBlocked.Issues),
		})
	case errors.Is(err, domain.ErrVersionConflict):
		writeError(w, http.StatusConflict, "version_conflict", err.Error())
	case errors.Is(err, domain.ErrFourEyes):
		writeError(w, http.StatusForbidden, "four_eyes", err.Error())
	case errors.Is(err, domain.ErrDuplicate):
		writeError(w, http.StatusConflict, "duplicate", err.Error())
	case errors.Is(err, domain.ErrInvalidState), errors.Is(err, domain.ErrFaultResolved):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.As(err, &blocked):
		writeJSON(w, http.StatusUnprocessableEntity, approvalBlockedDTO{
			Error:  errorBody{Code: "approval_blocked", Message: err.Error()},
			Issues: toIssues(blocked.Issues),
		})
	default:
		h.fail(w, r, err)
	}
}

// --- faults, spacecraft, alerts -------------------------------------------------

func (h *planHandlers) faultCatalog(w http.ResponseWriter, _ *http.Request) {
	out := make([]faultSpecDTO, len(domain.FaultCatalog))
	for i, s := range domain.FaultCatalog {
		out[i] = toFaultSpec(s)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) listFaults(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Faults(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]faultDTO, len(list))
	for i, f := range list {
		out[i] = toFault(f, h.now())
	}
	writeJSON(w, http.StatusOK, out)
}

type faultReq struct {
	Kind            string     `json:"kind"`
	SatelliteID     int        `json:"satelliteId,omitempty"`
	StationID       string     `json:"stationId,omitempty"`
	From            *time.Time `json:"from,omitempty"`
	DurationMinutes float64    `json:"durationMinutes"`
	Magnitude       float64    `json:"magnitude,omitempty"`
	Reason          string     `json:"reason,omitempty"`
}

func (h *planHandlers) injectFault(w http.ResponseWriter, r *http.Request) {
	var req faultReq
	if !h.decode(w, r, &req) {
		return
	}
	fr := usecase.FaultRequest{
		Kind: domain.FaultKind(req.Kind), SatelliteID: req.SatelliteID, StationID: req.StationID,
		Duration: time.Duration(req.DurationMinutes * float64(time.Minute)), Magnitude: req.Magnitude, Reason: req.Reason,
	}
	if req.From != nil {
		fr.From = *req.From
	}
	f, err := h.svc.InjectFault(r.Context(), operator(r), fr)
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toFault(f, h.now()))
}

func (h *planHandlers) resolveFault(w http.ResponseWriter, r *http.Request) {
	f, err := h.svc.ResolveFault(r.Context(), operator(r), r.PathValue("fid"))
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toFault(f, h.now()))
}

func (h *planHandlers) spacecraft(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Spacecraft(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]spacecraftDTO, len(list))
	for i, s := range list {
		out[i] = spacecraftDTO{SatelliteID: s.SatelliteID, Mode: s.Mode, StorageMB: s.StorageMB, CapacityMB: s.CapacityMB,
			ClockOffsetSec: s.ClockOffsetSec, PayloadOK: s.PayloadOK, AsOf: s.AsOf, Stale: s.Stale,
			CommandsOnBoard: s.CommandsOnBoard, CommandSlots: s.CommandSlots}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) alerts(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	list := h.svc.Alerts(after)
	out := make([]alertDTO, len(list))
	for i, a := range list {
		out[i] = toAlert(a)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *planHandlers) ackAlert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("aid"))
	if err != nil {
		h.badRequest(w, "alert id must be a number")
		return
	}
	a, err := h.svc.AckAlert(operator(r), id)
	if err != nil {
		h.failPlan(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAlert(a))
}

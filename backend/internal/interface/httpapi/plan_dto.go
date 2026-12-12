package httpapi

import (
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type targetDTO struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Customer string  `json:"customer"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Priority int     `json:"priority"`
	Mode     string  `json:"mode"`
	// Plans that image this order (not superseded), earliest first.
	Plans     []orderPlanDTO `json:"plans"`
	CreatedBy string         `json:"createdBy,omitempty"`
}

type orderPlanDTO struct {
	PlanID       string    `json:"planId"`
	Name         string    `json:"name"`
	Revision     int       `json:"revision"`
	Status       string    `json:"status"`
	Acquisitions int       `json:"acquisitions"`
	First        time.Time `json:"first"`
}

type limitsDTO struct {
	StorageCapacityMB     float64            `json:"storageCapacityMB"`
	ImagingDataRateMBps   map[string]float64 `json:"imagingDataRateMBps"`
	DownlinkRateMBps      float64            `json:"downlinkRateMBps"`
	MaxImagingSecPerOrbit float64            `json:"maxImagingSecPerOrbit"`
	MinIncidenceDeg       float64            `json:"minIncidenceDeg"`
	MaxIncidenceDeg       float64            `json:"maxIncidenceDeg"`
	SlewMarginSec         float64            `json:"slewMarginSec"`
	MinImagingSec         float64            `json:"minImagingSec"`
	MaxImagingSec         float64            `json:"maxImagingSec"`
	CommandLeadTimeSec    float64            `json:"commandLeadTimeSec"`
	TLEWarnHours          float64            `json:"tleWarnHours"`
	TLEStaleHours         float64            `json:"tleStaleHours"`
	CommandTableSlots     int                `json:"commandTableSlots"`
	PrepassCheckSec       float64            `json:"prepassCheckSec"`
}

type opportunityDTO struct {
	SatelliteID       int       `json:"satelliteId"`
	SatelliteName     string    `json:"satelliteName"`
	TargetID          string    `json:"targetId"`
	Start             time.Time `json:"start"`
	End               time.Time `json:"end"`
	IncidenceStartDeg float64   `json:"incidenceStartDeg"`
	IncidenceEndDeg   float64   `json:"incidenceEndDeg"`
	BestIncidenceDeg  float64   `json:"bestIncidenceDeg"`
	SuggestedStart    time.Time `json:"suggestedStart"`
	SuggestedEnd      time.Time `json:"suggestedEnd"`
}

type activityDTO struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	SatelliteID int       `json:"satelliteId"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	TargetID    string    `json:"targetId,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	StationID   string    `json:"stationId,omitempty"`
	Locked      bool      `json:"locked,omitempty"`
}

type issueDTO struct {
	Severity    string   `json:"severity"`
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	ActivityIDs []string `json:"activityIds"`
}

type storagePointDTO struct {
	Time   time.Time `json:"time"`
	UsedMB float64   `json:"usedMB"`
}

type storageDTO struct {
	SatelliteID int               `json:"satelliteId"`
	CapacityMB  float64           `json:"capacityMB"`
	Points      []storagePointDTO `json:"points"`
}

type auditDTO struct {
	Time    time.Time `json:"time"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Detail  string    `json:"detail,omitempty"`
	Version int       `json:"version"`
}

type planSummaryDTO struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	ParentID       string      `json:"parentId,omitempty"`
	Revision       int         `json:"revision"`
	Status         string      `json:"status"`
	Version        int         `json:"version"`
	Start          time.Time   `json:"start"`
	End            time.Time   `json:"end"`
	ActivityCount  int         `json:"activityCount"`
	CreatedBy      string      `json:"createdBy"`
	CreatedAt      time.Time   `json:"createdAt"`
	UpdatedBy      string      `json:"updatedBy"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	Contributors   []string    `json:"contributors"`
	ApprovedBy     string      `json:"approvedBy,omitempty"`
	ApprovedAt     *time.Time  `json:"approvedAt,omitempty"`
	RegisteredBy   string      `json:"registeredBy,omitempty"`
	RegisteredAt   *time.Time  `json:"registeredAt,omitempty"`
	RegistrationID string      `json:"registrationId,omitempty"`
	Checksum       string      `json:"commandChecksum,omitempty"`
	Pending        *pendingDTO `json:"pendingRegistration,omitempty"`
	// RegisterBy is the deadline for registration (shortly before the first
	// uplink pass). Absent when the plan has no uplink.
	RegisterBy *time.Time `json:"registerBy,omitempty"`
}

type planViewDTO struct {
	planSummaryDTO
	Activities []activityDTO `json:"activities"`
	Validation struct {
		Errors   int          `json:"errors"`
		Warnings int          `json:"warnings"`
		Issues   []issueDTO   `json:"issues"`
		Storage  []storageDTO `json:"storage"`
	} `json:"validation"`
	Contacts []passDTO  `json:"contacts"`
	Audit    []auditDTO `json:"audit"`
}

type proposalDTO struct {
	Activity activityDTO `json:"activity"`
	Reason   string      `json:"reason"`
}

type changeDTO struct {
	Kind       string       `json:"kind"`
	ActivityID string       `json:"activityId"`
	Before     *activityDTO `json:"before,omitempty"`
	After      *activityDTO `json:"after,omitempty"`
	Fields     []string     `json:"fields,omitempty"`
}

type diffDTO struct {
	ParentID string      `json:"parentId,omitempty"`
	Changes  []changeDTO `json:"changes"`
}

type paramDTO struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type commandDTO struct {
	Seq         int        `json:"seq"`
	Time        time.Time  `json:"time"`
	SatelliteID int        `json:"satelliteId"`
	ActivityID  string     `json:"activityId"`
	UplinkID    string     `json:"uplinkId,omitempty"`
	Opcode      string     `json:"opcode"`
	Params      []paramDTO `json:"params"`
	State       string     `json:"state,omitempty"`
	Detail      string     `json:"detail,omitempty"`
}

type commandsDTO struct {
	Checksum string       `json:"checksum"`
	Preview  bool         `json:"preview"`
	Commands []commandDTO `json:"commands"`
}

type approvalBlockedDTO struct {
	Error  errorBody  `json:"error"`
	Issues []issueDTO `json:"issues"`
}

// --- mappers -----------------------------------------------------------------

func toTarget(t domain.Target) targetDTO {
	return targetDTO{ID: t.ID, Name: t.Name, Customer: t.Customer, Lat: t.Location.LatDeg, Lon: t.Location.LonDeg, Priority: t.Priority, Mode: string(t.Mode), CreatedBy: t.CreatedBy}
}

func toLimits(l domain.SpacecraftLimits) limitsDTO {
	rates := map[string]float64{}
	for k, v := range l.ImagingDataRateMBps {
		rates[string(k)] = v
	}
	return limitsDTO{
		StorageCapacityMB: l.StorageCapacityMB, ImagingDataRateMBps: rates, DownlinkRateMBps: l.DownlinkRateMBps,
		MaxImagingSecPerOrbit: l.MaxImagingSecPerOrbit, MinIncidenceDeg: l.MinIncidenceDeg, MaxIncidenceDeg: l.MaxIncidenceDeg,
		SlewMarginSec: l.SlewMargin.Seconds(), MinImagingSec: l.MinImaging.Seconds(), MaxImagingSec: l.MaxImaging.Seconds(),
		CommandLeadTimeSec: l.CommandLeadTime.Seconds(),
		TLEWarnHours:       l.TLEWarnAge.Hours(), TLEStaleHours: l.MaxTLEAge.Hours(),
		CommandTableSlots: l.CommandTableSlots, PrepassCheckSec: l.PrepassCheck.Seconds(),
	}
}

func toOpportunity(o usecase.Opportunity) opportunityDTO {
	return opportunityDTO{
		SatelliteID: o.SatelliteID, SatelliteName: o.SatelliteName, TargetID: o.TargetID, Start: o.Start, End: o.End,
		IncidenceStartDeg: round(o.IncidenceStartDeg, 1), IncidenceEndDeg: round(o.IncidenceEndDeg, 1), BestIncidenceDeg: round(o.BestIncidenceDeg, 1),
		SuggestedStart: o.SuggestedStart, SuggestedEnd: o.SuggestedEnd,
	}
}

func toActivity(a domain.Activity) activityDTO {
	return activityDTO{ID: a.ID, Type: string(a.Type), SatelliteID: a.SatelliteID, Start: a.Start, End: a.End, TargetID: a.TargetID, Mode: string(a.Mode), StationID: a.StationID, Locked: a.Locked}
}

func toIssues(issues []domain.Issue) []issueDTO {
	out := make([]issueDTO, len(issues))
	for i, is := range issues {
		ids := is.ActivityIDs
		if ids == nil {
			ids = []string{}
		}
		out[i] = issueDTO{Severity: string(is.Severity), Code: is.Code, Message: is.Message, ActivityIDs: ids}
	}
	return out
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func toPlanSummary(p domain.Plan) planSummaryDTO {
	contributors := p.Contributors
	if contributors == nil {
		contributors = []string{}
	}
	return planSummaryDTO{
		ID: p.ID, Name: p.Name, ParentID: p.ParentID, Revision: p.Revision, Status: string(p.Status), Version: p.Version,
		Start: p.Start, End: p.End, ActivityCount: len(p.Activities),
		CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt, UpdatedBy: p.UpdatedBy, UpdatedAt: p.UpdatedAt, Contributors: contributors,
		ApprovedBy: p.ApprovedBy, ApprovedAt: timePtr(p.ApprovedAt),
		RegisteredBy: p.RegisteredBy, RegisteredAt: timePtr(p.RegisteredAt), RegistrationID: p.RegistrationID,
		Checksum: p.CommandChecksum, RegisterBy: timePtr(p.RegisterBy()), Pending: toPending(p.Pending),
	}
}

func toPlanView(v usecase.PlanView) planViewDTO {
	out := planViewDTO{planSummaryDTO: toPlanSummary(v.Plan)}
	out.Activities = make([]activityDTO, len(v.Plan.Activities))
	for i, a := range v.Plan.Activities {
		out.Activities[i] = toActivity(a)
	}
	out.Validation.Errors = v.Report.Count(domain.SeverityError)
	out.Validation.Warnings = v.Report.Count(domain.SeverityWarning)
	out.Validation.Issues = toIssues(v.Report.Issues)
	out.Validation.Storage = make([]storageDTO, len(v.Report.Storage))
	for i, s := range v.Report.Storage {
		pts := make([]storagePointDTO, len(s.Points))
		for j, p := range s.Points {
			pts[j] = storagePointDTO{Time: p.Time, UsedMB: p.UsedMB}
		}
		out.Validation.Storage[i] = storageDTO{SatelliteID: s.SatelliteID, CapacityMB: s.CapacityMB, Points: pts}
	}
	out.Contacts = make([]passDTO, len(v.Contacts))
	for i, c := range v.Contacts {
		out.Contacts[i] = toPass(c)
	}
	out.Audit = make([]auditDTO, len(v.Plan.Audit))
	for i, a := range v.Plan.Audit {
		out.Audit[i] = auditDTO{Time: a.Time, Actor: a.Actor, Action: a.Action, Detail: a.Detail, Version: a.Version}
	}
	return out
}

func toChange(c domain.Change) changeDTO {
	out := changeDTO{Kind: string(c.Kind), ActivityID: c.ActivityID, Fields: c.Fields}
	if c.Before != nil {
		b := toActivity(*c.Before)
		out.Before = &b
	}
	if c.After != nil {
		a := toActivity(*c.After)
		out.After = &a
	}
	return out
}

func toCommand(c domain.Command) commandDTO {
	params := make([]paramDTO, len(c.Params))
	for i, p := range c.Params {
		params[i] = paramDTO{Key: p.Key, Value: p.Value}
	}
	return commandDTO{Seq: c.Seq, Time: c.Time, SatelliteID: c.SatelliteID, ActivityID: c.ActivityID, UplinkID: c.UplinkID, Opcode: c.Opcode, Params: params}
}

// --- execution -----------------------------------------------------------------

type batchDTO struct {
	UplinkID    string    `json:"uplinkId"`
	SatelliteID int       `json:"satelliteId"`
	StationID   string    `json:"stationId"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Commands    int       `json:"commands"`
	State       string    `json:"state"`
	Detail      string    `json:"detail,omitempty"`
}

type eventDTO struct {
	Time           time.Time `json:"time"`
	RegistrationID string    `json:"registrationId"`
	SatelliteID    int       `json:"satelliteId,omitempty"`
	ActivityID     string    `json:"activityId,omitempty"`
	Kind           string    `json:"kind"`
	Severity       string    `json:"severity,omitempty"`
	Message        string    `json:"message"`
}

type attentionDTO struct {
	Severity    string   `json:"severity"`
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	ActivityIDs []string `json:"activityIds"`
	Action      string   `json:"action,omitempty"`
	FaultID     string   `json:"faultId,omitempty"`
	Runbook     []string `json:"runbook,omitempty"`
}

type executionDTO struct {
	PlanID    string            `json:"planId"`
	Status    string            `json:"status"`
	AsOf      time.Time         `json:"asOf"`
	States    map[string]string `json:"states"`
	Summary   map[string]int    `json:"summary"`
	Attention []attentionDTO    `json:"attention"`
	Batches   []batchDTO        `json:"batches"`
	Commands  []commandDTO      `json:"commands"`
	Events    []eventDTO        `json:"events"`
}

type outageDTO struct {
	ID        string    `json:"id"`
	StationID string    `json:"stationId"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"createdBy,omitempty"`
}

func toOutage(o domain.Outage) outageDTO {
	return outageDTO{ID: o.ID, StationID: o.StationID, From: o.From, To: o.To, Reason: o.Reason, CreatedBy: o.CreatedBy}
}

func toExecution(v usecase.ExecutionView) executionDTO {
	out := executionDTO{
		PlanID: v.Plan.ID, Status: string(v.Plan.Status), AsOf: v.AsOf,
		States: map[string]string{}, Summary: map[string]int{},
		Attention: make([]attentionDTO, len(v.Report.Attention)),
		Batches:   make([]batchDTO, len(v.Batches)),
		Commands:  make([]commandDTO, len(v.Commands)),
		Events:    make([]eventDTO, len(v.Events)),
	}
	for id, s := range v.Report.States {
		out.States[id] = string(s)
	}
	for s, n := range v.Report.Summary {
		out.Summary[string(s)] = n
	}
	for i, a := range v.Report.Attention {
		ids := a.ActivityIDs
		if ids == nil {
			ids = []string{}
		}
		out.Attention[i] = attentionDTO{Severity: string(a.Severity), Code: a.Code, Message: a.Message, ActivityIDs: ids, Action: a.Action, FaultID: a.FaultID, Runbook: a.Runbook}
	}
	for i, b := range v.Batches {
		out.Batches[i] = batchDTO{UplinkID: b.UplinkID, SatelliteID: b.SatelliteID, StationID: b.StationID, Start: b.Start, End: b.End, Commands: b.Commands, State: string(b.State), Detail: b.Detail}
	}
	for i, c := range v.Commands {
		out.Commands[i] = toCommand(c.Command)
		out.Commands[i].State, out.Commands[i].Detail = string(c.State), c.Detail
	}
	for i, e := range v.Events {
		out.Events[i] = eventDTO{Time: e.Time, RegistrationID: e.RegistrationID, SatelliteID: e.SatelliteID, ActivityID: e.ActivityID, Kind: e.Kind, Severity: string(e.Severity), Message: e.Message}
	}
	return out
}

// --- faults ----------------------------------------------------------------------

type pendingDTO struct {
	RequestedBy string     `json:"requestedBy"`
	RequestedAt time.Time  `json:"requestedAt"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"lastError,omitempty"`
	LastAttempt *time.Time `json:"lastAttempt,omitempty"`
}

func toPending(p *domain.PendingRegistration) *pendingDTO {
	if p == nil {
		return nil
	}
	return &pendingDTO{RequestedBy: p.RequestedBy, RequestedAt: p.RequestedAt, Attempts: p.Attempts, LastError: p.LastError, LastAttempt: timePtr(p.LastAttempt)}
}

type faultSpecDTO struct {
	Kind             string   `json:"kind"`
	Title            string   `json:"title"`
	Category         string   `json:"category"`
	Scope            string   `json:"scope"`
	Severity         string   `json:"severity"`
	Detection        string   `json:"detection"`
	Effect           string   `json:"effect"`
	Runbook          []string `json:"runbook"`
	MagnitudeLabel   string   `json:"magnitudeLabel,omitempty"`
	MagnitudeUnit    string   `json:"magnitudeUnit,omitempty"`
	MagnitudeDefault float64  `json:"magnitudeDefault,omitempty"`
	MagnitudeMin     float64  `json:"magnitudeMin,omitempty"`
	MagnitudeMax     float64  `json:"magnitudeMax,omitempty"`
	Instant          bool     `json:"instant,omitempty"`
}

func toFaultSpec(s domain.FaultSpec) faultSpecDTO {
	return faultSpecDTO{Kind: string(s.Kind), Title: s.Title, Category: s.Category, Scope: string(s.Scope), Severity: string(s.Severity),
		Detection: s.Detection, Effect: s.Effect, Runbook: s.Runbook, MagnitudeLabel: s.MagnitudeLabel, MagnitudeUnit: s.MagnitudeUnit,
		MagnitudeDefault: s.MagnitudeDefault, MagnitudeMin: s.MagnitudeMin, MagnitudeMax: s.MagnitudeMax, Instant: s.Instant}
}

type faultDTO struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	SatelliteID int        `json:"satelliteId,omitempty"`
	StationID   string     `json:"stationId,omitempty"`
	From        time.Time  `json:"from"`
	To          *time.Time `json:"to,omitempty"`
	End         *time.Time `json:"end,omitempty"`
	Magnitude   float64    `json:"magnitude,omitempty"`
	Reason      string     `json:"reason,omitempty"`
	CreatedBy   string     `json:"createdBy,omitempty"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
	ResolvedBy  string     `json:"resolvedBy,omitempty"`
	Status      string     `json:"status"` // scheduled, active, resolved, ended
}

func toFault(f domain.Fault, now time.Time) faultDTO {
	status := "active"
	switch end := f.End(); {
	case !f.ResolvedAt.IsZero() && !f.ResolvedAt.After(now):
		status = "resolved"
	case !end.IsZero() && !end.After(now):
		status = "ended"
	case f.From.After(now):
		status = "scheduled"
	}
	return faultDTO{ID: f.ID, Kind: string(f.Kind), SatelliteID: f.SatelliteID, StationID: f.StationID, From: f.From, To: timePtr(f.To), End: timePtr(f.End()),
		Magnitude: f.Magnitude, Reason: f.Reason, CreatedBy: f.CreatedBy, ResolvedAt: timePtr(f.ResolvedAt), ResolvedBy: f.ResolvedBy, Status: status}
}

type spacecraftDTO struct {
	SatelliteID     int       `json:"satelliteId"`
	Mode            string    `json:"mode"`
	StorageMB       float64   `json:"storageMB"`
	CapacityMB      float64   `json:"capacityMB"`
	ClockOffsetSec  float64   `json:"clockOffsetSec"`
	PayloadOK       bool      `json:"payloadOk"`
	CommandsOnBoard int       `json:"commandsOnBoard"`
	CommandSlots    int       `json:"commandSlots"`
	AsOf            time.Time `json:"asOf"`
	Stale           bool      `json:"stale"`
}

type alertDTO struct {
	ID          int        `json:"id"`
	Time        time.Time  `json:"time"`
	PlanID      string     `json:"planId"`
	Severity    string     `json:"severity"`
	Code        string     `json:"code"`
	Message     string     `json:"message"`
	FaultID     string     `json:"faultId,omitempty"`
	ActivityIDs []string   `json:"activityIds"`
	AckedBy     string     `json:"ackedBy,omitempty"`
	AckedAt     *time.Time `json:"ackedAt,omitempty"`
}

func toAlert(a usecase.Alert) alertDTO {
	ids := a.ActivityIDs
	if ids == nil {
		ids = []string{}
	}
	return alertDTO{ID: a.ID, Time: a.Time, PlanID: a.PlanID, Severity: string(a.Severity), Code: a.Code, Message: a.Message, FaultID: a.FaultID,
		ActivityIDs: ids, AckedBy: a.AckedBy, AckedAt: timePtr(a.AckedAt)}
}

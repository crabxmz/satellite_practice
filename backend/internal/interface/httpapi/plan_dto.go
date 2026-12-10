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
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ParentID       string     `json:"parentId,omitempty"`
	Revision       int        `json:"revision"`
	Status         string     `json:"status"`
	Version        int        `json:"version"`
	Start          time.Time  `json:"start"`
	End            time.Time  `json:"end"`
	ActivityCount  int        `json:"activityCount"`
	CreatedBy      string     `json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedBy      string     `json:"updatedBy"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	Contributors   []string   `json:"contributors"`
	ApprovedBy     string     `json:"approvedBy,omitempty"`
	ApprovedAt     *time.Time `json:"approvedAt,omitempty"`
	RegisteredBy   string     `json:"registeredBy,omitempty"`
	RegisteredAt   *time.Time `json:"registeredAt,omitempty"`
	RegistrationID string     `json:"registrationId,omitempty"`
	Checksum       string     `json:"commandChecksum,omitempty"`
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
	Opcode      string     `json:"opcode"`
	Params      []paramDTO `json:"params"`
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
	return targetDTO{ID: t.ID, Name: t.Name, Customer: t.Customer, Lat: t.Location.LatDeg, Lon: t.Location.LonDeg, Priority: t.Priority, Mode: string(t.Mode)}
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
	return activityDTO{ID: a.ID, Type: string(a.Type), SatelliteID: a.SatelliteID, Start: a.Start, End: a.End, TargetID: a.TargetID, Mode: string(a.Mode), StationID: a.StationID}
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
		Checksum: p.CommandChecksum,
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
	return commandDTO{Seq: c.Seq, Time: c.Time, SatelliteID: c.SatelliteID, ActivityID: c.ActivityID, Opcode: c.Opcode, Params: params}
}

package domain

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

var (
	// ErrVersionConflict means the plan changed since the client last read it
	// (optimistic concurrency). The client must reload and retry.
	ErrVersionConflict = errors.New("plan was modified by someone else")
	// ErrInvalidState means the action is not allowed in the plan's status.
	ErrInvalidState = errors.New("action not allowed in current plan state")
	// ErrFourEyes means the approver also edited the plan.
	ErrFourEyes = errors.New("four-eyes rule: approver must not have edited this revision")
	// ErrRegistrationWindowClosed means the first uplink pass is too close
	// (or over), so the sequence can no longer reach the spacecraft.
	ErrRegistrationWindowClosed = errors.New("registration window closed")
	// ErrRegistrationRejected means the control system refused the sequence.
	ErrRegistrationRejected = errors.New("control system rejected the sequence")
	// ErrControlSystemUnavailable is a transient failure: the control system
	// cannot be reached. Registrations are queued and retried.
	ErrControlSystemUnavailable = errors.New("control system unavailable")
	// ErrScheduleConflict means the sequence collides with commands already
	// on the timeline (another plan won a race to the same satellite or antenna).
	ErrScheduleConflict = errors.New("schedule conflict")
	// ErrRegistrationQueued means the registration was recorded but the
	// control system could not be reached; it will be retried automatically.
	ErrRegistrationQueued = errors.New("registration queued")
	// ErrFaultResolved means the fault is already closed.
	ErrFaultResolved = errors.New("fault already resolved")
	// ErrDuplicate: the thing being created already exists.
	ErrDuplicate = errors.New("already exists")
)

// PendingRegistration is the outbox entry for a registration in flight:
// it is recorded before the control system is called, so a crash or a
// control-system outage can never leave the spacecraft with commands the
// plan store does not know about. The reconciler resolves it by looking the
// registration up (idempotent per plan and checksum) or retrying.
type PendingRegistration struct {
	Checksum    string
	RequestedBy string
	RequestedAt time.Time
	Attempts    int
	LastError   string
	LastAttempt time.Time
}

// RegistrationLead is how long before its first uplink pass a sequence must
// be registered, so the ground station can load it.
const RegistrationLead = 2 * time.Minute

// RegisterBy is the latest time the plan can be registered: shortly before
// its first uncommitted uplink pass starts. It is zero when the plan has no
// uplink.
func (p Plan) RegisterBy() time.Time {
	var first time.Time
	for _, a := range p.Activities {
		if a.Type == ActivityUplink && !a.Locked && (first.IsZero() || a.Start.Before(first)) {
			first = a.Start
		}
	}
	if first.IsZero() {
		return first
	}
	return first.Add(-RegistrationLead)
}

// ActivityType is what a satellite does during an activity.
type ActivityType string

const (
	ActivityImaging  ActivityType = "imaging"
	ActivityDownlink ActivityType = "downlink"
	// ActivityUplink is a commanding pass: the ground station sends the
	// time-tagged command batch that the satellite will execute later.
	// Without it, a "registered" plan never reaches the spacecraft.
	ActivityUplink ActivityType = "uplink"
)

// ImagingMode is a SAR acquisition mode. Each mode trades area for detail
// and has its own data rate.
type ImagingMode string

const (
	ModeStripmap  ImagingMode = "stripmap"
	ModeSpotlight ImagingMode = "spotlight"
)

// Activity is one scheduled operation on one satellite.
type Activity struct {
	ID          string
	Type        ActivityType
	SatelliteID int
	Start       time.Time
	End         time.Time
	// Imaging only.
	TargetID string
	Mode     ImagingMode
	// Downlink and uplink.
	StationID string
	// Locked marks an activity that is already committed on board (or in the
	// past) when a revision is created. Its commands came from an earlier
	// registration, so it cannot be edited and is not commanded again.
	Locked bool
}

// IsGroundContact reports whether the activity uses a ground station.
func (a Activity) IsGroundContact() bool {
	return a.Type == ActivityDownlink || a.Type == ActivityUplink
}

// CanShareTime reports whether two activities on the same satellite may
// overlap. An S-band command uplink and an X-band data downlink can run in
// the same pass through the same station. Everything else needs the
// satellite's full attention.
func CanShareTime(a, b Activity) bool {
	return a.IsGroundContact() && b.IsGroundContact() && a.Type != b.Type && a.StationID == b.StationID
}

// Duration returns how long the activity lasts.
func (a Activity) Duration() time.Duration { return a.End.Sub(a.Start) }

// Overlaps reports whether two activities overlap once each is extended by
// margin. The margin models slew/transition time between activities.
func (a Activity) Overlaps(b Activity, margin time.Duration) bool {
	return a.Start.Before(b.End.Add(margin)) && b.Start.Before(a.End.Add(margin))
}

// Target is a customer imaging order.
type Target struct {
	ID       string
	Name     string
	Customer string
	Location Geodetic
	Priority int // 1 = highest
	Mode     ImagingMode
	// CreatedBy and CreatedAt are set for orders entered in the console.
	CreatedBy string
	CreatedAt time.Time
}

// PlanStatus is a plan's position in its lifecycle:
//
//	draft ──approve──▶ approved ──register──▶ registered
//	  ▲                    │                     │
//	  └──────── revise (new draft revision) ◀────┘
//
// Only drafts can be edited. Approved and registered plans are frozen.
// A change needs a new revision, which is diffed against its parent.
type PlanStatus string

const (
	PlanDraft      PlanStatus = "draft"
	PlanApproved   PlanStatus = "approved"
	PlanRegistered PlanStatus = "registered"
	PlanSuperseded PlanStatus = "superseded"
)

// AuditEntry records who did what to a plan.
type AuditEntry struct {
	Time    time.Time
	Actor   string
	Action  string
	Detail  string
	Version int
}

// Plan is an operation plan for the fleet over a time window.
type Plan struct {
	ID       string
	Name     string
	ParentID string // revision this plan was derived from
	Revision int
	Start    time.Time
	End      time.Time
	Status   PlanStatus
	// Version increments on every change and drives optimistic locking.
	Version    int
	Activities []Activity

	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    time.Time
	Contributors []string // everyone who edited this revision

	ApprovedBy string
	ApprovedAt time.Time

	// Commands are generated and frozen at approval.
	Commands        []Command
	CommandChecksum string

	RegisteredBy   string
	RegisteredAt   time.Time
	RegistrationID string
	// Pending is set while a registration is in flight (outbox).
	Pending *PendingRegistration

	Audit []AuditEntry
}

// Clone returns a deep copy so callers can't mutate stored plans.
func (p Plan) Clone() Plan {
	c := p
	c.Activities = slices.Clone(p.Activities)
	c.Contributors = slices.Clone(p.Contributors)
	c.Audit = slices.Clone(p.Audit)
	if p.Pending != nil {
		pr := *p.Pending
		c.Pending = &pr
	}
	c.Commands = make([]Command, len(p.Commands))
	for i, cmd := range p.Commands {
		cmd.Params = slices.Clone(cmd.Params)
		c.Commands[i] = cmd
	}
	return c
}

// Activity returns the activity with the given ID.
func (p *Plan) Activity(id string) (*Activity, bool) {
	for i := range p.Activities {
		if p.Activities[i].ID == id {
			return &p.Activities[i], true
		}
	}
	return nil, false
}

// SortActivities orders activities by start time, then ID, for stable output.
func (p *Plan) SortActivities() {
	slices.SortStableFunc(p.Activities, func(a, b Activity) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
}

// RequireDraft returns ErrInvalidState unless the plan can be edited.
func (p *Plan) RequireDraft() error {
	if p.Status != PlanDraft {
		return fmt.Errorf("%w: plan is %s; create a revision to change it", ErrInvalidState, p.Status)
	}
	return nil
}

// Touch records an edit: bumps the version, stamps the editor and adds them
// to the contributor list used by the four-eyes check.
func (p *Plan) Touch(actor string, now time.Time, action, detail string) {
	p.Version++
	p.UpdatedBy = actor
	p.UpdatedAt = now
	if !slices.Contains(p.Contributors, actor) {
		p.Contributors = append(p.Contributors, actor)
	}
	p.Audit = append(p.Audit, AuditEntry{Time: now, Actor: actor, Action: action, Detail: detail, Version: p.Version})
}

// Approve freezes a valid draft and attaches its command sequence. The
// caller must pass the validation result for exactly this version.
func (p *Plan) Approve(actor string, now time.Time, report ValidationReport, cmds []Command, checksum string) error {
	if err := p.RequireDraft(); err != nil {
		return err
	}
	if slices.Contains(p.Contributors, actor) {
		return fmt.Errorf("%w (%s edited it)", ErrFourEyes, actor)
	}
	if n := report.Count(SeverityError); n > 0 {
		return &ApprovalBlockedError{Issues: report.Issues}
	}
	if len(p.Activities) == 0 {
		return fmt.Errorf("%w: an empty plan cannot be approved", ErrInvalidState)
	}
	p.Status = PlanApproved
	p.ApprovedBy, p.ApprovedAt = actor, now
	p.Commands, p.CommandChecksum = cmds, checksum
	p.Version++
	p.Audit = append(p.Audit, AuditEntry{
		Time: now, Actor: actor, Action: "approved", Version: p.Version,
		Detail: fmt.Sprintf("%d activities, %d commands, %d warnings acknowledged, checksum %s", len(p.Activities), len(cmds), report.Count(SeverityWarning), checksum[:12]),
	})
	return nil
}

// MarkRegistered records that the satellite control system accepted the
// command sequence.
func (p *Plan) MarkRegistered(actor string, now time.Time, registrationID string) error {
	if p.Status != PlanApproved {
		return fmt.Errorf("%w: only approved plans can be registered (plan is %s)", ErrInvalidState, p.Status)
	}
	p.Status = PlanRegistered
	p.Pending = nil
	p.RegisteredBy, p.RegisteredAt, p.RegistrationID = actor, now, registrationID
	p.Version++
	p.Audit = append(p.Audit, AuditEntry{Time: now, Actor: actor, Action: "registered", Detail: "control system id " + registrationID, Version: p.Version})
	return nil
}

// RegistrationBlockedError carries validation errors found when re-checking
// an approved plan just before registration (e.g. another plan was registered
// in between, or new orbit data arrived).
type RegistrationBlockedError struct{ Issues []Issue }

func (e *RegistrationBlockedError) Error() string {
	n := 0
	for _, i := range e.Issues {
		if i.Severity == SeverityError {
			n++
		}
	}
	return fmt.Sprintf("plan no longer valid: %d error(s) found when re-checking before registration; revise it", n)
}

// ApprovalBlockedError carries the validation errors that prevent approval.
type ApprovalBlockedError struct{ Issues []Issue }

func (e *ApprovalBlockedError) Error() string {
	n := 0
	for _, i := range e.Issues {
		if i.Severity == SeverityError {
			n++
		}
	}
	return fmt.Sprintf("plan has %d validation error(s); fix them before approval", n)
}

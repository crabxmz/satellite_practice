# Satellite Mission Planning Console (practice project)

A full-stack demo of the operator tooling behind a LEO SAR satellite
constellation, covering the whole loop:

**plan → validate → approve → register → uplink → execute → reconcile → recover**

- **Go backend** (Clean Architecture, REST): SGP4 propagation; contact and
  imaging-access prediction; a constraint checker; command sequence
  generation with uplink batching; and a simulated satellite control system
  and spacecraft that uplinks, executes and reports back. It also supports
  injected anomalies and rolling revisions that leave committed work alone.
- **React + TypeScript frontend** with three views:
  - **Monitor**: Deck.gl ground tracks.
  - **Planning**: an editable drag-and-drop timeline with validation on the
    bars and four-eyes approval.
  - **Operations**: execution against the plan, attention items with
    one-click recovery, telemetry, and training injects.

| Operations: a station outage invalidates the registered plan | Planning: the recovery revision, with re-booked contacts proposed |
|---|---|
| ![operations](docs/operations-attention.png) | ![recovery](docs/planning-recovery.png) |

> By default the backend loads the real, publicly catalogued **StriX TLEs from
> CelesTrak** (cached 6 h). If CelesTrak is unreachable it falls back to a
> synthetic four-satellite `SAR-DEMO` constellation, and the header says so.
> `TLE_SOURCE=demo` forces the synthetic data, which is what the tests use.
> Ground stations, customer orders and spacecraft limits are illustrative, not
> any operator's real network or specs.

## How the project maps to the role

| What the role needs | Where it is |
|---|---|
| Create operation plans | Planning: orders → imaging opportunities → timeline (`usecase/planning.go`, `frontend/src/planning`) |
| Generate command sequences | `domain/commands.go`: deterministic, time-tagged, **each command assigned to the uplink pass that carries it**, SHA-256 checksum |
| Register to the satellite control system | `ControlSystem` port. The simulated adapter checks integrity, uplink timing and idempotency, and supersedes earlier registrations. |
| Manage daily operations | Operations view: execution state per activity, uplink batches, telemetry log, attention items |
| Mission planning parameters | SAR incidence windows, contact windows, storage model, uplink deadlines |
| Reduce manual intervention | **Auto-schedule contacts** books both the uplinks that carry commands and the downlinks that empty recorders, as proposals |
| Human-in-the-loop | Proposals are never auto-applied. Four-eyes approval. Recovery is one click, but a person approves it. |
| Safety, speed, usability | Committed work is locked; validation runs against live data; problems come first with the fix next to them |
| Visualisation | Deck.gl map, D3-scaled timelines with execution overlays, storage chart |
| Go concurrency, Clean Architecture | errgroup pools, CAS updates, singleflight, ports and adapters, a deterministic simulator |
| UI testing strategy | 56 Vitest tests: pure rules, components, drag/keyboard, workflows against a fake API |

## Closing the loop: "registered" is not "on board"

Time-tagged commands only run if they reach the spacecraft during a ground
contact **before** they are due. This project models that explicitly.

```
 plan ─► approve ─► register ─► UPLINK pass ─► on board ─► execute ─► telemetry ─► reconcile
                                    │ fails?                 │ fails?                  │
                                    ▼                        ▼                         ▼
                              commands skipped         activity failed          attention + recovery
```

- **Uplink activities.** Commanding passes are scheduled like any other activity.
  They may share a pass with a downlink at the same station (S-band commanding
  alongside X-band data).
- **`no_uplink` rule.** Every activity's first command must be preceded by an
  uplink of that satellite ending ≥ 2 min earlier. Each command is assigned to
  the latest such pass, which is visible in the command table and the inspector.
- **Automation books uplinks.** For each uncovered activity it picks the
  *latest* feasible pass before the deadline, so the batch is as fresh as
  possible, while avoiding slew and antenna conflicts and station outages.
- **Simulated control system and spacecraft** (`infrastructure/controlsystem`).
  It is lazy and deterministic: each status request advances the registration
  to "now". Uplink passes are acknowledged or fail (station outage, link loss).
  Commands execute, fail (payload fault, no ground lock), or are skipped
  because they never reached the satellite.
- **Reconciliation** (`domain/execution.go`) turns command and batch reports
  into operator-facing states (`planned → on board → in progress → completed`,
  or `failed`, `missed`, `cancelled`) and into **attention items**:

| Code | Raised when | Suggested action |
|---|---|---|
| `uplink_failed` | A commanding pass was not acknowledged; lists the activities that will not run | Recovery revision |
| `imaging_failed` / `downlink_failed` | Execution reported an error | Re-task the order / re-book the downlink |
| `activity_missed` | The time tag passed with the commands not on board | Recovery revision |
| `at_risk` | Starts within 15 min and its batch failed | Act now |
| `plan_invalidated` | Upcoming activities fail validation against **current** orbit data or ground status; the reasons are listed | Recovery revision |
| `committed_contact_at_risk` | Committed (on-board) work falls in a new outage and will fail | Plan a replacement |

### Rolling revisions: never re-command what is already working

Revising a registered plan rolls it forward:

- **Locked**: anything in the past, starting within the command lead time, or
  whose commands are **already on board**. It cannot be edited, is not commanded
  again, and keeps its state from the original registration.
- **Dropped**: committed work that failed, was missed or was cancelled, because
  it did not happen. This is recorded in the audit log.
- **Editable**: everything else, which is re-commanded through new uplinks.

When the revision is registered, the control system **supersedes** the old
registration. Pending commands are cancelled, except those of activities the
revision kept. The Operations view merges both registrations, so locked
activities still show their true state.

![recovered](docs/operations-recovered.png)

### Training injects and the simulation clock

Operators rehearse anomalies. The Operations view can **declare a station
outage** or **apply an orbit determination update** (shifting a satellite
along-track by N seconds), which is what invalidates approved geometry in real
life. Both feed into validation and the simulator, exactly as real data would.

`SIM_SPEED` accelerates the single server clock (for example ×30: a day runs in
48 minutes). The frontend syncs to `/api/v1/clock`, so countdowns, "now" lines
and validation always agree with the server. It never uses the browser's clock.

## Planning features

1. **Orders → opportunities.** For each satellite, windows when the target is at
   15°–45° SAR incidence; one click adds an acquisition centred on the best
   geometry.
2. **Timeline editing.** Drag, ±10 s arrow-key nudges, Ctrl+wheel zoom, and an
   overview strip. Locked bars cannot be moved.
3. **Continuous validation.** Errors and warnings are drawn on the bars and
   listed with jump-to links.
4. **Auto-schedule contacts.** Hatched proposals (violet for uplinks, blue for
   downlinks) that you accept or discard.
5. **Four-eyes approval.** It re-validates the exact version and freezes the
   commands with a checksum.
6. **Register** with the uplink batches, then **revise** with a diff against
   the parent.

### Constraint checks (`domain/validate.go`)

| Code | Severity | Rule |
|---|---|---|
| `no_uplink` | error | Commands must be on board ≥ 2 min before the activity's first command |
| `short_uplink` | error | A commanding pass needs ≥ 90 s to load and verify |
| `no_contact` | error | Up- and downlinks must lie within a contact window |
| `station_outage` | error | No contacts during a declared outage |
| `antenna_conflict` | error | One antenna serves one satellite at a time |
| `activity_overlap` / `insufficient_slew_time` | error | One thing at a time, ≥ 60 s to re-point (uplink and downlink in the same pass are allowed) |
| `incidence_out_of_range` / `target_not_visible` | error | SAR needs 15°–45° incidence for the whole acquisition |
| `imaging_duration`, `duty_cycle_exceeded`, `storage_overflow` | error | 10–60 s acquisitions; ≤ 120 s imaging per orbit; 64 GB recorder |
| `too_late_to_command` | error | New draft activities need ≥ 10 min of lead time |
| `conflicts_with_registered_plan` / `antenna_booked` | error | Another **registered plan** already commands the satellite or books the antenna (also re-checked at registration) |
| `committed_contact_at_risk` | warning | Locked contact during an outage |
| `empty_uplink`, `empty_downlink`, `short_downlink` | warning | Wasted contact time |
| `storage_high`, `data_not_downlinked` | warning | Recorder above 80 %, data left on board |
| `aging_orbit_data` / `stale_orbit_data` | warning | TLE older than 24 h / 72 h (thresholds served by `/limits`; amber and red in the Monitor view) |

### Safety design

| Concern | Mechanism |
|---|---|
| Concurrent edits | Every mutation sends its base version. The store does compare-and-swap, and a stale write gets 409 and the UI reloads. Tested with 10-way concurrency. |
| Approving something other than what was reviewed | Approval validates version *N* and CAS-updates only if the plan is still *N* |
| Self-approval | 403 `four_eyes`; the UI explains why the button is disabled |
| Changing frozen plans | Approved and registered plans are immutable; changes go through a revision |
| Commands that never reach the spacecraft | The `no_uplink` rule; the control system rejects commands without a pass that completes before them |
| Double commanding after replanning | Committed and on-board activities are locked; supersede keeps them and cancels the rest |
| Corrupted sequences | SHA-256 checked at approval, at registration, and by the control system |
| Retries | Registration is idempotent per (plan, checksum), even after the commands' times have passed |
| Two plans commanding one satellite | Validation treats other registered plans as fixed commitments (except plans in the same revision lineage); approval and registration both re-check |
| Approval going stale | Approved plans show a "register by" deadline (2 min before the first uplink pass); after it, Register is disabled with a pointer to Revise and the API returns `registration_window_closed` |
| Automation surprises | Proposals only; nothing changes until a person accepts |
| Traceability | Append-only audit log per plan, plus a telemetry event log per registration |

## Architecture

```
backend/
├── cmd/server/                  composition root, config, demo seed, graceful shutdown
└── internal/
    ├── domain/                  pure business logic
    │   ├── plan.go              Plan, Activity (imaging/downlink/uplink, locked), lifecycle
    │   ├── validate.go          constraint rules, uplink coverage, storage simulation
    │   ├── commands.go          command generation, uplink batching, checksum, diff
    │   ├── execution.go         execution states, reconciliation, attention items
    │   └── tle.go               TLE parsing, along-track orbit updates
    ├── usecase/                 application services and ports
    │   ├── planning.go          opportunities, editing, contact automation, approval, registration
    │   └── execution.go         execution view, rolling revisions, outages, orbit updates
    ├── infrastructure/
    │   ├── propagator/          SGP4 adapter
    │   ├── repository/          TLEs, stations, orders, plans (CAS), outages
    │   └── controlsystem/       simulated control system and spacecraft
    ├── simclock/                accelerated simulation clock
    └── interface/httpapi/       REST handlers, DTOs, error mapping
frontend/src/
├── planning/                    workspace, timeline, orders, inspector, panels, rules, zoom hook
├── operations/                  execution view, attention, event log, batches, training injects
├── components/                  monitoring map and charts
├── api/  hooks/  lib/           typed client, polling, operator identity, simulation clock, geometry
```

## API

| Method & path | Purpose |
|---|---|
| `GET /api/v1/clock` | Server (simulation) time and speed |
| `GET /api/v1/satellites`, `…/{id}/groundtrack`, `GET /api/v1/passes`, `/groundstations` | Monitoring |
| `POST /api/v1/satellites/{id}/orbit-update` | Inject new elements `{alongTrackShiftSec}` |
| `GET /api/v1/targets`, `/limits`, `/opportunities?target=` | Orders, spacecraft limits, imaging windows |
| `GET\|POST /api/v1/plans`, `GET /api/v1/plans/{id}` | Plans, with validation, storage, contacts and audit |
| `POST …/activities`, `PATCH\|DELETE …/activities/{aid}` | Versioned edits |
| `POST …/proposals/contacts` | Proposed uplinks and downlinks |
| `POST …/approve`, `…/register`, `…/revisions` | Workflow |
| `GET …/diff`, `…/commands`, `…/execution` | Revision diff, commands (with uplink IDs), reconciled execution |
| `GET\|POST /api/v1/outages`, `DELETE /api/v1/outages/{oid}` | Ground station outages |

Errors use `{"error":{"code","message"}}`:

| Status | Codes |
|---|---|
| 400 | `bad_request` |
| 403 | `four_eyes` |
| 404 | `not_found` |
| 409 | `version_conflict`, `invalid_state`, `registration_window_closed` |
| 422 | `approval_blocked` / `registration_blocked` (with `issues[]`), `registration_rejected` |

## Running it

Requirements: Go 1.24+ and Node 22+.

```bash
make demo               # API on :8080 with a ×30 clock and occasional failures
make dev-api            # same at real time
make dev-api-demo       # synthetic constellation, offline
cd frontend && npm install && npm run dev    # UI on http://localhost:5173
```

The server seeds a **registered** "Daily operation plan" that is already
executing, and a **draft** "Next-day plan". Things to try:

- **Operations**: watch uplinks get acknowledged and acquisitions complete.
  Declare an outage at the station of the next scheduled uplink, then
  **Create recovery revision**.
- **Planning**, in the revision: committed work is locked. Delete the contacts
  flagged with `station_outage`, press **Auto-schedule contacts**, accept, then
  switch the operator to `dave`, **Approve** and **Register**.
- **Operations** again: the revision runs, and the old registration shows as
  superseded in the event log.

```bash
make test               # go vet + go test -race, then tsc + vitest
make e2e                # Playwright: complete plan → four-eyes approve → register → Operations
```

| Env var | Default | Meaning |
|---|---|---|
| `SIM_SPEED` | `1` | Simulation clock acceleration |
| `SIM_UPLINK_FAIL_RATE` / `SIM_PAYLOAD_FAIL_RATE` | `0.05` / `0.03` | Random failure rates (deterministic per item) |
| `TLE_SOURCE` | `celestrak` | `celestrak` (demo fallback if unreachable) or `demo` |
| `SEED_PLAN` | `true` | Seed the registered and draft plans |
| `ADDR`, `CORS_ORIGIN`, `STATIC_DIR`, `CELESTRAK_URL` | | Server settings |

## Tests

- **Go** (all with `-race`):
  - Every constraint rule, including uplink coverage and outages.
  - Command-to-uplink assignment, reconciliation states and attention items.
  - Simulator behaviour: nominal run, outages, failure rates, supersede,
    idempotency.
  - End to end on real SGP4 geometry: a nominal closed loop; **proactive
    recovery from a station outage**; a payload failure dropped from the
    revision; **an orbit update invalidating a registered plan**; on-board work
    staying committed in a revision.
  - The HTTP contract for every endpoint and error code.
- **Browser end-to-end** (`frontend/e2e`, runs in CI): the most frequent
  workflow against the real Go server, from finishing a draft with
  auto-scheduled contacts, through four-eyes approval and registration, to
  seeing it in Operations.
- **Frontend** (56 tests): simulation clock sync; action rules; timeline
  rendering, drag and keyboard; locked and executed bars; inspector; Operations
  view (attention first, one-click recovery, event filter, outage injection);
  and workspace flows against a fake API.

## Known limitations and next steps

- **In-memory state.** Production would use PostgreSQL (with a `version`
  column), and telemetry would be ingested from the real control system
  instead of polled from a simulator.
- **No authentication.** Use SSO and roles (planner, approver, operator).
- **Simplified physics.** Spherical-Earth incidence, no attitude or slew-rate or
  power model, TLE/SGP4 geometry.
- **Storage simulation is optimistic about committed work.** It assumes a
  locked downlink at risk still succeeds. It should treat at-risk contacts as
  failing, so automation books a replacement on its own.
- **Polling.** SSE or WebSockets would push telemetry and plan changes instantly.
- **Ideas:**
  - Selective unlock of on-board activities (deleting on-board time tags via
    an uplink).
  - Redundant uplinks for critical activities.
  - An optimiser for order selection by priority.
  - gRPC next to REST.
  - A CesiumJS globe.

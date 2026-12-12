# Satellite Mission Planning Console (practice project)

A full-stack demo of the operator tooling behind a LEO SAR satellite
constellation, covering the whole loop:

**plan → validate → approve → register → uplink → execute → reconcile → recover**

- **Go backend** (Clean Architecture, REST): SGP4 propagation; contact and
  imaging-access prediction; a constraint checker; command sequence
  generation with uplink batching; and a simulated satellite control system
  and spacecraft that uplinks, executes and reports back. It simulates the
  **10 most frequent production fault types** end to end (detection, effect,
  plan marks, attention, runbook, recovery), and supports rolling revisions that
  leave committed work alone.
- **Production hardening**:
  - registration serialised against a reproduced double-booking race;
  - a registration outbox with an automatic reconciler;
  - server-side operator identity, so four-eyes approval is enforced;
  - cached orbit geometry;
  - a readiness probe;
  - a background alert monitor.
- **React + TypeScript frontend** with three views:
  - **Monitor**: Deck.gl ground tracks.
  - **Planning**: an editable drag-and-drop timeline with validation on the
    bars and four-eyes approval.
  - **Operations**: execution against the plan, root-cause-first attention
    with runbooks, spacecraft telemetry, alerts, and fault injection.

| Operations: three faults, root cause first, each with its runbook | Planning: the same faults marked on the plan |
|---|---|
| ![operations](docs/faults-operations.png) | ![planning](docs/faults-planning.png) |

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
| Safety and reliability first | Fault catalog with runbooks; serialised registration; outbox and reconciler; authenticated four-eyes; alerts without anyone watching |
| UI testing strategy | 67 Vitest tests (pure rules, components, drag/keyboard, workflows against a fake API) plus Playwright end-to-end runs of the main workflow and a fault scenario |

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

## Production faults: simulated, marked, handled

The 10 fault types operations teams handle most often on a LEO smallsat
constellation, most frequent first (`domain/fault.go`). Each one is:

- **simulated**: it changes what happens in `infrastructure/controlsystem`;
- **marked in the plan**: validation codes on the affected bars, and a
  banner of known faults in the plan window;
- **marked in operations**: a fault band on the execution timeline, a
  root-cause attention item with its runbook, and an alert;
- **handled**: automatic handling plus an operator action.

| # | Fault | Simulated effect | Plan mark | Automatic handling | Operator handling |
|---|---|---|---|---|---|
| 1 | **Ground station outage** | Uplinks fail, downlinks get no lock | `station_outage` error; contacts drawn red | Automation routes around the station | Recovery revision, re-book contacts |
| 2 | **Uplink link loss** | Pass not acknowledged; its commands are skipped | `uplink_link_loss` | Automation avoids the station for uplinks | Revision; re-uplink in an earlier pass |
| 3 | **Downlink degraded** (rain fade) | Recorder drains at reduced throughput; data stays on board | `downlink_degraded` warning; storage simulated at that rate | A revision **starts from the real recorder fill from telemetry**; automation books extra downlinks elsewhere | Book extra downlinks |
| 4 | **Partial uplink** (CRC) | Part of the batch fails load verification; the batch is `partial` | `partial_uplink_risk` | Loaded work stays locked in a revision; only missing commands are re-commanded | Extra uplink before the first missing command |
| 5 | **On-board clock drift** | Acquisitions run but degraded ("image displaced ~30 km") | `clock_offset` warning | Telemetry shows the offset; state `degraded` | Time sync, resolve, re-task |
| 6 | **Ephemeris error** (orbit update) | Elements change; geometry moves | Incidence and contact errors | `plan_invalidated` raised on registered plans | Revise acquisitions and contacts |
| 7 | **Control system outage** | No uplinks; telemetry frozen and marked stale; registration refused | `control_system_unavailable` on uplinks | **Registrations are queued in the outbox and retried automatically**; stale telemetry is flagged, never assumed good | Escalate; review after recovery |
| 8 | **Payload fault** | Acquisition start fails | `payload_unavailable` error | Telemetry `PAYLOAD` flag | Re-task orders to other satellites |
| 9 | **Recorder degraded** | Usable capacity shrinks; acquisitions fail "recorder full" (cascades from failed downlinks) | `storage_overflow` against the reduced capacity | Storage checks use the degraded capacity | Downlink sooner, or drop orders |
| 10 | **Safe mode** | On-board timeline flushed; uplinks rejected until resolved | `satellite_safe_mode` error on every activity in the window | Telemetry `SAFE`; flushed activities shown as missed | Spacecraft team recovers; resolve, then revise |

A full recorder and a full command table are not in the list because they
are not equipment failures. They are planning errors or knock-on effects of
the faults above, such as failed downlinks or a degraded recorder. They are
caught by checks: validation, the registration re-check, the pre-pass
go/no-go, and rejection on board.

**Each plan sees only its own impact.** A fault appears on a plan only if it
hits one of that plan's activities during the fault window. It counts the
activities hit directly plus those whose commands a lost uplink was to
carry (`uplink_lost`). Tested live with three registered plans and an 8-hour
Svalbard outage:
- today's plan lost 11 activities (5 direct, 6 through lost uplinks);
- a second plan for today lost all 7, because its only uplink was via Svalbard;
- tomorrow's plan stayed clean.

Alerts in Operations are filtered to the selected plan; the header bell is
the inbox for all plans.

![per-plan fault views](docs/fault-per-plan.png)

**In Planning**, where the operator revises, a fault shows up in five places:
- a banner chip that pans the chart to the fault;
- a mark on the overview strip, so faults outside the visible time range are not missed;
- a band on the satellite row, or the station's contacts drawn as faulted;
- the validation message, which gives the fault window (for example `10:30–11:30Z`), so the operator knows whether moving the activity helps;
- an Inspector card on the selected activity, with a concrete fix such as "move it after 11:30Z or re-task the order to another satellite".

![revising around a fault](docs/planning-fault-revise.png)

Faults are injected from the Operations view (training) and behave exactly
like reported ones. Open faults are listed with their runbook and a
**Resolve** action. The attention list shows the root cause once and does not
repeat the symptoms it explains. Faults cascade realistically: a failed
downlink leaves data on board, and with a degraded recorder the next
acquisition fails "recorder full".

### Simulation clock

`SIM_SPEED` accelerates the single server clock (for example ×30: a day runs in
48 minutes). The frontend syncs to `/api/v1/clock`, so countdowns, "now" lines
and validation always agree with the server. It never uses the browser's clock.

## Production hardening

These fixes came from a review of the code under realistic conditions.
Each one has a regression test.

| Issue found | Evidence | Fix |
|---|---|---|
| **Two conflicting plans could both be registered**: a check-then-act race across plans | With 150 ms of control-system latency, both registrations succeeded in **10/10** trials | Registration is serialised (the validate → register → record step is atomic; with several instances this becomes a DB advisory lock or exclusion constraint). The control system, the authority over the on-board timeline, rejects colliding sequences (`schedule_conflict`) as a second check. Regression test: exactly one of two concurrent conflicting registrations wins. |
| **Dual write** between the plan store and the control system; parent supersede errors ignored | A crash between "control system accepted" and "plan updated" leaves orphaned on-board commands | **Outbox**: intent recorded before the call. A background **reconciler** looks the registration up (idempotent per plan and checksum) and completes it, or retries it, or abandons it with an audit record; it also repairs lineage. A control-system outage returns `202 Accepted` with a queued badge. Tested for crash recovery and outage → retry. |
| **Four-eyes approval was forgeable** with an `X-Operator` header | `curl -H "X-Operator: bob"` approved your own plan | Sign-in with server-issued session tokens. Identity comes from the token, the header is ignored, and anonymous changes get 401. Demo accounts locally; SSO in production. |
| **Every read recomputed 24 h of orbit geometry** | ~30 ms per poll; 40 concurrent polls took 1.12 s on 2 cores | Contact predictions cached by element set, stations and window: **~1 ms per poll, 40 concurrent in 0.12 s** |
| **Startup blocked on CelesTrak** | 10.6 s before the server listened | Listens immediately (24 ms) and seeds in the background; `/readyz` reports readiness |
| **Registration ignored the live recorder fill**: an approved plan was re-checked from an empty recorder | A downlink failing between approval and registration went unnoticed until the acquisition failed on board with "recorder full" | Every check of a plan that runs now or within 2 h (edit, approve, register, execution) starts from the telemetry fill. Activities that telemetry already reflects are not counted twice. |
| **Nothing checked a load just before it was sent** | Hours can pass between registration and the pass | **Pre-pass go/no-go**: 10 min before each uplink, what it carries is re-checked against the latest telemetry and orbit data. A failing check raises `uplink_no_go` (attention item with runbook, plus alert) while there is still time to revise. |
| **On-board command memory was not modelled** | Rolling revisions keep locked commands and add new ones, so the table can overflow | `command_table_full` in validation. The simulated spacecraft rejects a load that doesn't fit (the whole batch fails, as on a real spacecraft). Telemetry shows `CMD used/slots`. |
| **No detection without a browser open** | Telemetry was processed only on view | A background monitor scans every 5 s and raises deduplicated alerts (log and API; a pager in production), shown as a header bell with acknowledgement |

![queued registration](docs/registration-queued.png)

## Planning features

1. **Order book.**
   - Each order lists every live plan that images it, for example
     `PLN-0001 · reg` or `PLN-0003 · draft ×2`. The open plan is
     highlighted, and clicking a chip opens that plan.
   - Orders in no plan are flagged "not planned".
   - **+ New order** adds a customer order (name, customer, location,
     priority, mode); its imaging opportunities appear right away.

   ![order book](docs/order-book.png)
2. **Orders → opportunities.** For each satellite, windows when the target is at
   15°–45° SAR incidence; one click adds an acquisition centred on the best
   geometry.
3. **Timeline editing.** Drag, ±10 s arrow-key nudges, Ctrl+wheel zoom, and an
   overview strip. Locked bars cannot be moved.
4. **Continuous validation.** Errors and warnings are drawn on the bars and
   listed with jump-to links.
5. **Auto-schedule contacts.** Hatched proposals (violet for uplinks, blue for
   downlinks) that you accept or discard.
6. **Four-eyes approval.** It re-validates the exact version and freezes the
   commands with a checksum.
7. **Register** with the uplink batches, then **revise** with a diff against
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
| `imaging_duration`, `duty_cycle_exceeded`, `storage_overflow` | error | 10–60 s acquisitions; ≤ 120 s imaging per orbit; 64 GB recorder, **starting from the fill telemetry reports** (also at approval, registration and execution) |
| `command_table_full` | error | The on-board time-tagged command table (120 slots) must hold everything loaded and not yet executed after each uplink. Commands of locked work already sit there. |
| `too_late_to_command` | error | New draft activities need ≥ 10 min of lead time |
| `conflicts_with_registered_plan` / `antenna_booked` | error | Another **registered plan** already commands the satellite or books the antenna (also re-checked at registration) |
| `committed_contact_at_risk` / `committed_activity_at_risk` | warning | Locked work that a new outage, fault or full recorder will spoil: plan a replacement |
| `satellite_safe_mode`, `payload_unavailable`, `uplink_link_loss`, `control_system_unavailable` | error | Activity falls in a known fault window (see the fault catalog) |
| `clock_offset`, `downlink_degraded`, `partial_uplink_risk` | warning | Known degradation will impair the activity |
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
| Racing registrations | Serialised commit step, plus collision rejection by the control system (see Production hardening) |
| Lost or duplicated registrations | Outbox, idempotent lookup and reconciler |
| Identity | Server-issued sessions; the client cannot claim to be someone else |
| Traceability | Append-only audit log per plan (including queued and rejected registrations), a telemetry event log per registration, and the fault log |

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
    │   ├── fault.go             fault catalog (10 kinds, runbooks), fault model
    │   └── tle.go               TLE parsing, along-track orbit updates
    ├── usecase/                 application services and ports
    │   ├── planning.go          opportunities, editing, contact automation, approval, registration
    │   ├── execution.go         execution view, rolling revisions, orbit updates
    │   └── faults.go            fault injection and resolution, outbox reconciler, alerts
    ├── infrastructure/
    │   ├── propagator/          SGP4 adapter
    │   ├── repository/          TLEs, stations, orders, plans (CAS), fault log
    │   └── controlsystem/       simulated control system and spacecraft (shared per-satellite state, 10 fault effects, collision check)
    ├── simclock/                accelerated simulation clock
    └── interface/httpapi/       REST handlers, DTOs, error mapping, authentication
frontend/src/
├── planning/                    workspace, timeline, orders, inspector, panels, rules, zoom hook
├── operations/                  execution view, attention and runbooks, fault panel, telemetry strip, alerts
├── components/                  monitoring map and charts
├── api/  hooks/  lib/           typed client, polling, operator identity, simulation clock, geometry
```

## API

| Method & path | Purpose |
|---|---|
| `GET /api/v1/clock` | Server (simulation) time and speed |
| `GET /api/v1/satellites`, `…/{id}/groundtrack`, `GET /api/v1/passes`, `/groundstations` | Monitoring |
| `POST /api/v1/satellites/{id}/orbit-update` | Inject new elements `{alongTrackShiftSec}` |
| `GET /api/v1/targets`, `/limits`, `/opportunities?target=` | Order book (each order with the live plans that image it), spacecraft limits, imaging windows |
| `POST /api/v1/targets` | New customer order `{name, customer, lat, lon, priority 1–3, mode}`. Validated; names unique (409 `duplicate`). |
| `GET\|POST /api/v1/plans`, `GET /api/v1/plans/{id}` | Plans, with validation, storage, contacts and audit |
| `POST …/activities`, `PATCH\|DELETE …/activities/{aid}` | Versioned edits |
| `POST …/proposals/contacts` | Proposed uplinks and downlinks |
| `POST …/approve`, `…/register`, `…/revisions` | Workflow |
| `GET …/diff`, `…/commands`, `…/execution` | Revision diff, commands (with uplink IDs), reconciled execution |
| `GET\|POST /api/v1/outages`, `DELETE /api/v1/outages/{oid}` | Ground station outages (a view over `station_outage` faults) |
| `GET /api/v1/faults/catalog`, `GET\|POST /api/v1/faults`, `POST /api/v1/faults/{fid}/resolve` | Fault catalog and runbooks, fault log, injection, resolution |
| `GET /api/v1/spacecraft` | Telemetry per satellite: mode, recorder, clock offset, payload, stale flag |
| `GET /api/v1/alerts`, `POST /api/v1/alerts/{aid}/ack` | Alerts from the background monitor |
| `POST\|GET\|DELETE /api/v1/session` | Sign in, current operator, sign out |
| `GET /api/v1/healthz`, `/readyz` | Liveness, readiness |

Errors use `{"error":{"code","message"}}`:

| Status | Codes |
|---|---|
| 400 | `bad_request` |
| 202 | Registration accepted into the outbox (control system unreachable) |
| 401 | `unauthenticated`, `invalid_credentials` |
| 403 | `four_eyes` |
| 404 | `not_found` |
| 409 | `version_conflict`, `invalid_state`, `registration_window_closed`, `schedule_conflict`, `duplicate` |
| 422 | `approval_blocked` / `registration_blocked` (with `issues[]`), `registration_rejected` |
| 503 | `control_system_unavailable` |

## Running it

Requirements: Go 1.24+ and Node 22+.

```bash
make demo               # API on :8080 with a ×30 clock and occasional failures
make dev-api            # same at real time
make dev-api-demo       # synthetic constellation, offline
cd frontend && npm install && npm run dev    # UI on http://localhost:5173
```

Sign in with the header control. The demo accounts are `alice`, `bob`,
`carol`, `dave` and `ops`, and each password is the same as the username.
Switching operator means signing in as that person. The server seeds a
**registered** "Daily operation plan" that is already executing, and a
**draft** "Next-day plan". Things to try:

- **Operations**: watch uplinks get acknowledged and acquisitions complete.
  Declare an outage at the station of the next scheduled uplink, then
  **Create recovery revision**.
- **Planning**, in the revision: committed work is locked. Delete the contacts
  flagged with `station_outage`, press **Auto-schedule contacts**, accept, then
  switch the operator to `dave`, **Approve** and **Register**.
- **Operations** again: the revision runs, and the old registration shows as
  superseded in the event log.
- **Faults**: in Operations, inject a safe mode on a satellite of the daily
  plan. Telemetry shows SAFE, its row gets a band, the attention item shows
  the runbook, and Planning shows the fault banner and errors on the
  activities. Inject a **control system outage**, then register a plan: it is
  queued, and goes through by itself when the outage ends.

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
| `AUTH` | `on` | `off` trusts an `X-Operator` header (local development only) |
| `OPERATOR_ACCOUNTS` | `alice:alice,…,ops:ops` | `user:password` list for the demo sign-in |
| `ADDR`, `CORS_ORIGIN`, `STATIC_DIR`, `CELESTRAK_URL` | | Server settings |

## Tests

- **Go** (all with `-race`):
  - Every constraint rule, including uplink coverage and outages.
  - Command-to-uplink assignment, reconciliation states and attention items.
  - Simulator behaviour: nominal run, failure rates, supersede, idempotency,
    **one test per fault type**, the downlink-failure → recorder-full cascade,
    and collision rejection.
  - Production fixes: **concurrent conflicting registrations (exactly one
    wins, with 150 ms latency)**, outbox retry after a control-system outage,
    crash recovery by lookup, faults marking plans and resolving, revisions
    starting from telemetry storage, alert deduplication and acknowledgement,
    and authentication (forged headers rejected).
  - On-board resources: **registration blocked when telemetry shows the
    recorder filled after approval** (this test fails on the old code), the
    pre-pass `uplink_no_go` raised only inside its window, and the command
    table limit both planned and enforced on board.
  - End to end on real SGP4 geometry: a nominal closed loop; **proactive
    recovery from a station outage**; a payload failure dropped from the
    revision; **an orbit update invalidating a registered plan**; on-board work
    staying committed in a revision.
  - The HTTP contract for every endpoint and error code.
- **Browser end-to-end** (`frontend/e2e`, runs in CI), against the real Go
  server:
  - the most frequent workflow, from finishing a draft through four-eyes
    approval (with real sign-in) and registration to Operations;
  - a safe-mode fault, from injection through telemetry, timeline band and
    planning banner to resolution.
- **Frontend** (67 tests): simulation clock sync; action rules (including
  queued registration); timeline rendering, drag, keyboard and **fault
  marks**; locked and executed bars; sign-in and the auth header; the
  Operations view (runbooks, resolve, fault injection, telemetry, alerts); and
  workspace flows (fault banner, queued registration) against a fake API.

## Known limitations and next steps

- **In-memory state.** Plans, the fault log, alerts and the outbox are lost on
  restart. Production would use PostgreSQL, with a `version` column, an outbox
  table and an exclusion constraint on reserved satellite and antenna
  intervals, instead of the in-process lock. Telemetry would be ingested from
  the real control system.
- **Demo authentication.** Static accounts with hashed passwords. Production
  needs SSO (OIDC) with roles (planner, approver, operator); approval would be
  limited to the approver role.
- **Simplified physics.** Spherical-Earth incidence, no attitude or slew-rate or
  power model, TLE/SGP4 geometry.
- **Storage simulation is optimistic about committed work at risk.** Data left
  on board is now picked up from telemetry once it happens. A locked downlink
  that a new fault will spoil is still assumed to succeed until then (it is
  flagged `committed_activity_at_risk`).
- **Fault detection is declared, not inferred.** Faults are injected or
  reported. A next step is inferring them from telemetry patterns, for example
  repeated unacknowledged passes at one station suggesting `uplink_link_loss`.
- **Polling.** SSE or WebSockets would push telemetry and plan changes instantly.
- **Ideas:**
  - Selective unlock of on-board activities (deleting on-board time tags via
    an uplink).
  - Redundant uplinks for critical activities.
  - An optimiser for order selection by priority.
  - gRPC next to REST.
  - A CesiumJS globe.

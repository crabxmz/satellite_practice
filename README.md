# Satellite Mission Planning Console (practice project)

A full-stack demo of the operator tooling behind a LEO SAR satellite
constellation: monitoring where the satellites are, and **planning, validating,
approving and registering what they will do**.

- **Go backend** (Clean Architecture, REST): SGP4 orbit propagation, contact
  and imaging-access prediction, a constraint checker for operation plans, a
  command sequence generator, and a simulated satellite control system.
- **React + TypeScript frontend**: a Deck.gl ground-track map, an editable
  drag-and-drop plan timeline, validation feedback on the bars themselves, and
  approval/registration workflows with four-eyes review.

| Planning: a drag pushes an acquisition out of its geometry window | Monitoring |
|---|---|
| ![planning](docs/planning-validation.png) | ![monitor](docs/screenshot.png) |

> The default data is a synthetic four-satellite constellation (`SAR-DEMO-1..4`),
> an illustrative ground network and fictional customer orders. None of it
> describes any real operator's spacecraft, stations or customers. The spacecraft
> limits (storage, data rates, duty cycle) are plausible round numbers for a
> ~100 kg-class SAR smallsat, not real specs. Set `TLE_SOURCE=celestrak` to load
> real, publicly catalogued StriX TLEs from CelesTrak for the monitor view.

## Why this project looks the way it does

The target role builds the **user-facing tools of an in-house spacecraft control
subsystem**: turning flight dynamics and planning data into interfaces that let
operators create plans, generate command sequences and register them with the
satellite control system safely, with less manual work. This project is built
around that workflow, not just around drawing orbits.

| What the role needs | Where it is in this repo |
|---|---|
| Create operation plans | Planning tab: orders → imaging opportunities → plan timeline (`usecase/planning.go`, `planning/`) |
| Generate command sequences | `domain/commands.go`: deterministic, time-tagged, per-satellite numbering, SHA-256 checksum |
| Register to the satellite control system | `infrastructure/controlsystem`: port + simulated adapter that checks integrity and idempotency |
| Mission planning parameters | Imaging access windows from SAR incidence angle (15°–45°), contact windows, storage model |
| Reduce manual intervention | **Auto-schedule downlinks**: proposals the operator reviews, then accepts in one click |
| Human-in-the-loop | Proposals are never applied automatically; validation is shown on the bars; four-eyes approval |
| Safety and reliability first | Frozen approved plans, optimistic locking, checksums, audit trail, a full test suite |
| Dashboards and visualisation | Deck.gl map, D3-scaled contact plan, storage chart, altitude chart |
| Go: concurrency and Clean Architecture | errgroup worker pools, CAS updates, singleflight, ports and adapters |
| UI testing strategy | Vitest + Testing Library: pure rules, components, drag/keyboard, workflows against a fake API |

## The planning workflow

```
 orders ──► opportunities ──► draft plan ──► validate ──► approve ──► register
   (customer)  (SGP4 geometry)    ▲  edit/drag    (live)   (2nd person)  (control system)
                                  │                            │
                                  └────── revise (new draft revision + diff) ◄───┘
```

1. **Pick an order.** The left panel lists customer orders by priority. Selecting
   one computes, for every satellite, the windows when the target is seen at a
   usable radar incidence angle. Hovering a window highlights it on the timeline.
2. **Add an acquisition** with one click. It is centred on the best geometry in
   the window.
3. **Edit on the timeline.** Each satellite row shows ground contacts (top lane)
   and activities (bottom lane). Bars can be dragged, or nudged ±10 s with the
   arrow keys (Shift: ±60 s), and the inspector shows the generated commands for
   the selected activity. Every edit is versioned.
4. **Validate continuously.** Each response carries the full validation result.
   Errors outline bars in red and warnings in yellow, and the issue list jumps to
   the offending activity.
5. **Automate the tedious part.** *Auto-schedule downlinks* simulates onboard
   storage and books the shortest contacts that empty each recorder, avoiding
   antenna conflicts and slew violations. The results appear as hatched
   proposals, and the operator decides.
6. **Approve (four-eyes).** Anyone who edited the revision cannot approve it.
   Approval re-validates the exact version, refuses on any error, generates the
   command sequence and freezes it with a checksum.
7. **Register.** The frozen sequence goes to the control system adapter, which
   re-verifies the checksum, rejects commands in the past and is idempotent.
8. **Revise.** Approved or registered plans cannot be edited. A revision copies
   the activities with the same IDs, so the diff shows exactly what moved. When
   the revision is registered, its parent becomes *superseded*.

![revision diff](docs/planning-revision.png)

### Constraint checks (`backend/internal/domain/validate.go`)

The rules are pure functions over a `ValidationInput`. The use case precomputes
the orbit-dependent parts (contact windows, incidence over each acquisition), so
every rule can be unit-tested without SGP4.

| Code | Severity | Rule |
|---|---|---|
| `no_contact` | error | A downlink must lie fully inside a contact window of that satellite and station |
| `antenna_conflict` | error | One antenna can serve one satellite at a time |
| `activity_overlap` / `insufficient_slew_time` | error | A satellite does one thing at a time, with ≥ 60 s to re-point between activities |
| `incidence_out_of_range` / `target_not_visible` | error | SAR needs 15°–45° incidence for the whole acquisition |
| `imaging_duration` | error | Acquisitions last 10–60 s |
| `duty_cycle_exceeded` | error | ≤ 120 s of imaging per orbit (power and thermal budget) |
| `storage_overflow` | error | The recorder (64 GB) must not overflow; imaging fills it at the mode's data rate and downlinks drain it at 100 MB/s |
| `too_late_to_command` | error | Activities must start ≥ 10 min from now so commands can be uplinked |
| `outside_plan_window`, `unknown_*` | error | Referential and window integrity |
| `storage_high` | warning | Recorder above 80 % |
| `data_not_downlinked` | warning | Data still on board at plan end, so customers would not receive it |
| `empty_downlink`, `short_downlink` | warning | Wasted contact time |
| `stale_orbit_data` | warning | TLE older than 72 h, so the geometry checks are unreliable |

### Safety design

| Concern | Mechanism |
|---|---|
| Two operators editing at once | Every mutation sends the version it was based on. The repository does compare-and-swap, and a stale write gets **409** and the UI reloads with an explanation. A test runs 10 concurrent edits and expects exactly 1 winner. |
| Approving something different from what was reviewed | Approval validates version *N* and then CAS-updates only if the plan is still *N* |
| Self-approval | Contributors to a revision are recorded. The backend returns **403 four_eyes**, and the UI disables the button and says why. |
| Changing an approved plan | Approved and registered plans are immutable; changes require a revision |
| Corrupted or altered command sequence | SHA-256 over a canonical encoding, checked at approval, at registration, and again by the control system |
| Retried registration | The control system is idempotent per (plan, checksum) |
| "Who did that?" | An append-only audit entry on every transition, with actor and version |
| Automation surprises | Automation returns proposals only. Nothing changes until a human accepts. |

## Monitoring view

| Area | What it does |
|---|---|
| **Fleet panel** | Live lat/lon/altitude (5 s refresh), next contact countdown, TLE age warning |
| **Ground track map** | Deck.gl: land, graticule, day/night terminator, past and future tracks split at the antimeridian, station visibility circles, tooltips |
| **Contact plan** | 13-hour Gantt of passes per station, with a "now" line |
| **Upcoming contacts and altitude profile** | AOS countdowns, durations, max elevation; osculating altitude chart |

## Architecture

```
backend/
├── cmd/server/                  composition root, config, demo seed, graceful shutdown
└── internal/
    ├── domain/                  pure business logic, no dependencies
    │   ├── tle.go               TLE parsing and validation
    │   ├── plan.go              Plan, Activity, lifecycle (draft → approved → registered)
    │   ├── validate.go          constraint rules and storage simulation
    │   └── commands.go          command sequence generation, checksum, revision diff
    ├── usecase/                 application services and ports
    │   ├── tracking.go          fleet status, ground tracks
    │   ├── passes.go            contact prediction
    │   └── planning.go          opportunities, editing, automation, approval, registration
    ├── infrastructure/
    │   ├── propagator/          SGP4 adapter (go-satellite)
    │   ├── repository/          TLEs (demo/CelesTrak), stations, orders, plans (CAS store)
    │   └── controlsystem/       simulated satellite control system
    └── interface/httpapi/       REST handlers, DTOs, error mapping, middleware
frontend/src/
├── api/                         typed client mirroring the Go DTOs
├── components/                  monitoring: map, contact plan, tables, charts
├── planning/                    planning: workspace, timeline, orders, inspector, panels, rules
├── hooks/                       polling with abort, operator identity, clock, element size
└── lib/                         geometry (antimeridian, footprint, sun), formatting, colours
```

Dependencies only point inward (`httpapi → usecase → domain`). Infrastructure
implements interfaces declared in `usecase`, and only `cmd/server` knows the
concrete types. Swapping the in-memory plan store for PostgreSQL, or the
simulated control system for a real gRPC client, touches one adapter each.

### Concurrency

- **Pass prediction and imaging opportunities** fan out per satellite or
  (satellite, station) pair on an `errgroup` with `SetLimit`. Results go into
  pre-sized slices, so no mutex is needed, and the first error cancels the rest.
- **Plan store**: the read-modify-write runs under a lock with a version check,
  which gives the same guarantee as `UPDATE … WHERE version = $n` in SQL.
- **CelesTrak client**: RWMutex cache plus `singleflight`, falling back to stale
  data and then to demo data.
- **Request contexts** have deadlines that are checked inside propagation loops.
- CI runs `go test -race`.

### Algorithms

- **Contacts**: 30 s scan of elevation above the mask, bisection to 1 s for
  AOS/LOS, ternary search for TCA.
- **Imaging access**: the same edge-finding on `incidence = 90° − elevation`
  seen from the target, plus a 5 s sweep for the best (steepest) geometry.
- **Downlink automation**: greedy in time order. For each contact, it simulates
  storage with the activities accepted so far, books just enough time to empty
  the recorder (plus margin), and skips the contact if it would conflict on the
  satellite or the antenna.

## API

| Method & path | Purpose |
|---|---|
| `GET /api/v1/satellites`, `/satellites/{id}`, `/satellites/{id}/groundtrack` | Fleet state and tracks |
| `GET /api/v1/groundstations`, `GET /api/v1/passes` | Stations and contact windows |
| `GET /api/v1/targets`, `GET /api/v1/limits` | Customer orders, spacecraft limits |
| `GET /api/v1/opportunities?target=&start=&duration=` | Imaging access windows |
| `GET /api/v1/plans`, `POST /api/v1/plans` | List / create plans |
| `GET /api/v1/plans/{id}` | Plan, validation, storage profiles, contacts and audit in one payload |
| `POST /api/v1/plans/{id}/activities` | Add activities `{version, activities[]}` |
| `PATCH /api/v1/plans/{id}/activities/{aid}` | Move or resize `{version, start, end}` |
| `DELETE /api/v1/plans/{id}/activities/{aid}?version=` | Remove |
| `POST /api/v1/plans/{id}/proposals/downlinks` | Automation proposals (not applied) |
| `POST /api/v1/plans/{id}/approve` | `{version}`, four-eyes, freezes commands |
| `POST /api/v1/plans/{id}/register` | `{version}`, sends to the control system |
| `POST /api/v1/plans/{id}/revisions` | New draft revision |
| `GET /api/v1/plans/{id}/diff`, `/commands` | Revision diff; frozen or preview command sequence |

Mutations identify the operator with an `X-Operator` header. In production this
would come from SSO or session auth, never from a client-supplied header.
Errors use `{"error":{"code","message"}}`:

| Status | Codes | What the UI does |
|---|---|---|
| 400 | `bad_request` | Shows the message |
| 403 | `four_eyes` | Asks for another operator |
| 404 | `not_found` | Shows the message |
| 409 | `version_conflict` | Reloads and explains |
| 409 | `invalid_state` | Shows the message |
| 422 | `approval_blocked` | Includes `issues[]`; the UI switches to the validation tab |

## Running it

Requirements: Go 1.24+ and Node 22+.

```bash
make dev-api            # API on :8080, with a seeded demo plan by "alice"
cd frontend && npm install && npm run dev    # UI on http://localhost:5173
```

To try the four-eyes flow, open **Planning**, press *Auto-schedule downlinks*,
accept the proposals, then change the operator name in the header to `bob` and
approve.

```bash
make test               # go vet + go test -race, then tsc + vitest
docker build -t stallite-practice . && docker run -p 8080:8080 stallite-practice
```

| Env var | Default | Meaning |
|---|---|---|
| `ADDR` | `:8080` | Listen address |
| `TLE_SOURCE` | `demo` | `demo` (synthetic, re-epoched to today) or `celestrak` |
| `CELESTRAK_URL` | STRIX name query | Any CelesTrak `FORMAT=TLE` URL |
| `CORS_ORIGIN` | `http://localhost:5173` | Allowed dev origin |
| `STATIC_DIR` | *(off)* | Serve a built frontend from this directory |
| `SEED_PLAN` | `true` | Create a demo draft at startup |

## Tests

- **Go**: domain rules table-driven per constraint; the plan lifecycle and
  four-eyes rule; deterministic command generation and checksum; revision diff;
  SGP4 against the Vallado reference; the full workflow on real geometry
  (opportunity → proposals → approve → register → revise → supersede);
  10-way concurrent edits; and the HTTP contract including every error code.
  Domain coverage is 87 %, HTTP 85 %.
- **Frontend**: 49 tests. These cover the action rules (who may approve, and
  why not), timeline rendering, click, keyboard and **drag** rescheduling, frozen
  plans rejecting edits, panels, and workspace flows against a fake API
  (four-eyes, approve with version, conflict reload, accepting proposals).

## Known limitations and next steps

- **State is in memory.** A real deployment would use PostgreSQL with a
  `version` column and an outbox for registration events.
- **No authentication.** The operator name is self-declared. Use SSO and role-based
  permissions (planner, approver, observer).
- **Simplified physics.** Spherical-Earth incidence, no attitude or slew-rate
  model, a duty-cycle proxy instead of an energy and eclipse model, and TLE/SGP4
  geometry. Real planning uses precise orbit data and a proper power simulation.
- **Polling, not push.** Server-sent events or WebSockets would make
  multi-operator edits appear instantly.
- **Ideas:** gRPC next to REST (the use cases are transport-agnostic),
  undo/redo, an antenna-booking view per station, an optimiser for imaging
  selection by order priority, and a CesiumJS globe for polar passes.

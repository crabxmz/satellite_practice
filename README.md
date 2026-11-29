# Satellite Mission Planning Console (practice project)

A small full-stack demo of the kind of operator tooling used to plan and monitor
a LEO SAR satellite constellation:

- A **Go** backend that propagates orbits from TLEs with **SGP4** and predicts
  ground-station contacts. It uses Clean Architecture and a REST API.
- A **React + TypeScript** frontend with a **Deck.gl** ground-track map, a
  Gantt-style contact plan and an altitude chart.

![screenshot](docs/screenshot.png)

> The default data is a synthetic four-satellite constellation (`SAR-DEMO-1..4`)
> and an illustrative ground network. It does not describe any real operator's
> spacecraft or stations. Set `TLE_SOURCE=celestrak` to load real, publicly
> catalogued StriX TLEs from CelesTrak.

## Features

| Area | What it does |
|---|---|
| **Fleet panel** | Live lat/lon/altitude for every satellite (5 s refresh), next contact countdown, and a **TLE age warning** when elements are older than 72 h |
| **Ground track map** | Deck.gl layers: land, graticule, day/night terminator, past (45 min) and future (2.5 h) tracks split at the antimeridian, station visibility circles computed from the selected satellite's altitude, tooltips, click to select |
| **Contact plan** | 13-hour Gantt chart (D3 scales + SVG): one row per station, one bar per pass, a "now" line, details on hover, click a bar to select the satellite |
| **Upcoming contacts** | AOS, countdown/"in progress", duration and max elevation for the selected satellite |
| **Altitude profile** | Osculating altitude over the track window (the ~25 km ripple comes from Earth's oblateness and eccentricity) |
| **Resilience** | Last good data stays on screen when the API fails; errors appear in the status pill |

## Architecture

```
backend/
├── cmd/server/                  composition root: wiring, config, graceful shutdown
└── internal/
    ├── domain/                  pure types + TLE parsing/validation (no deps)
    ├── usecase/                 application logic + ports (interfaces)
    │   ├── tracking.go          fleet status, ground tracks
    │   └── passes.go            contact prediction
    ├── infrastructure/
    │   ├── propagator/          SGP4 adapter (go-satellite)
    │   └── repository/          embedded demo TLEs, CelesTrak client, stations
    └── interface/httpapi/       REST handlers, DTOs, middleware
frontend/src/
├── api/                         typed client mirroring the Go DTOs
├── components/                  map, timeline, tables, charts
├── hooks/                       polling with abort, clock, element size
└── lib/                         geometry (antimeridian, footprint, sun), formatting
```

Dependencies only point inward: `httpapi → usecase → domain`, and the
infrastructure packages implement interfaces declared in `usecase`.
`cmd/server` is the only package that knows the concrete types.

### Concurrency

- **Pass prediction** runs every (satellite, station) pair as a separate job
  on an `errgroup` with a bounded worker pool (`SetLimit`). Each job writes
  to its own slice index, so no mutex is needed. The first error cancels the
  rest through the shared context.
- **Fleet status** propagates all satellites in parallel the same way and
  keeps the output order.
- The **CelesTrak repository** caches under an `RWMutex` and uses
  `singleflight`, so a burst of requests on an expired cache triggers one
  upstream fetch. If that fetch fails it serves stale data, then falls back
  to the demo data.
- Every request has a context deadline that is checked inside the
  propagation loops. Cancelled or expired requests stop early.
- `go test -race` runs in CI. One test calls a single orbit from 8
  goroutines to prove the SGP4 adapter is safe for concurrent use.

### Pass prediction algorithm

1. Prepare the SGP4 model **once** per satellite. Initialisation costs much
   more than a single evaluation.
2. Sample elevation every 30 s and watch for sign changes of
   `elevation − mask`.
3. **Bisect** each rising and falling edge to 1 s to get AOS and LOS.
4. **Ternary-search** between AOS and LOS for the time of max elevation (TCA).
5. Passes that cross the edges of the window are clipped to the window.

The usecase tests check this against an analytic elevation function where the
crossings are known exactly. The HTTP tests run it against real SGP4 and check
physical sanity: durations under 16 min, TCA within [AOS, LOS] and so on.

## API

| Method & path | Query | Returns |
|---|---|---|
| `GET /api/v1/satellites` | | fleet with current position |
| `GET /api/v1/satellites/{id}` | | one satellite |
| `GET /api/v1/satellites/{id}/groundtrack` | `start` (RFC 3339), `duration` (`3h`), `step` (`30s`) | sampled sub-satellite points |
| `GET /api/v1/groundstations` | | station list |
| `GET /api/v1/passes` | `start`, `duration` (≤ 7 days), `satellite`, `station` | contact windows sorted by AOS |
| `GET /api/v1/healthz` | | `{"status":"ok"}` |

Errors look like `{"error": {"code": "bad_request", "message": "..."}}`. They
use 400 for validation, 404 for unknown IDs, 422 for propagation failures and
504 for timeouts.

```bash
curl 'localhost:8080/api/v1/passes?duration=6h&station=svb' | jq '.passes[0]'
```

## Running it

Requirements: Go 1.24+ and Node 22+.

```bash
# terminal 1 – API on :8080
make dev-api            # or: make dev-api-live   (real STRIX TLEs from CelesTrak)

# terminal 2 – UI on http://localhost:5173 (proxies /api to :8080)
cd frontend && npm install && npm run dev
```

Tests:

```bash
make test               # go vet + go test -race, then tsc + vitest
```

Single container (the API also serves the built UI):

```bash
docker build -t stallite-practice . && docker run -p 8080:8080 stallite-practice
```

| Env var | Default | Meaning |
|---|---|---|
| `ADDR` | `:8080` | listen address |
| `TLE_SOURCE` | `demo` | `demo` or `celestrak` |
| `CELESTRAK_URL` | STRIX name query | any CelesTrak `FORMAT=TLE` URL |
| `CORS_ORIGIN` | `http://localhost:5173` | allowed dev origin |
| `STATIC_DIR` | *(off)* | serve a built frontend from this directory |

## Tests

- **Go** (≈78 % statement coverage): TLE parsing and checksum validation; SGP4
  against the Vallado reference vector for satellite 00005; physical sanity
  checks (altitude band, inclination limit, overhead elevation ≈ 90°); pass
  finding against an analytic model; concurrency and cancellation; CelesTrak
  caching, singleflight and fallback with `httptest`; and the HTTP API end to
  end, including the error contract.
- **Frontend** (Vitest + Testing Library): antimeridian splitting, footprint
  and sun-position maths, formatting, the API client's error mapping, and the
  satellite list, timeline, pass table and App flows. WebGL is stubbed in
  jsdom.

## Known limitations / next steps

- **Mercator cuts off the poles:** sun-synchronous satellites near ±82°
  latitude can be just off-screen. A `GlobeView` or CesiumJS 3D globe would
  fix this.
- **One-second time resolution:** the `go-satellite` library propagates and
  stores the TLE epoch in whole seconds, which is fine for planning and
  visualisation. Precise imaging geometry would need a sub-second propagator
  and precise orbit data (for example onboard GNSS) instead of TLEs.
- **Very short passes:** passes under ~30 s at the mask edge can be missed by
  the coarse scan. Lowering the step trades CPU for completeness.
- **Ideas:** a gRPC API next to REST (the use cases are already
  transport-agnostic), SAR imaging swath polygons and target access windows,
  antenna conflict detection on the contact plan, and a WebSocket or SSE
  push instead of polling.

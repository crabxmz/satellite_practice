import { useCallback, useEffect, useMemo, useState } from "react";

import { api } from "./api/client";
import type { GroundTrack } from "./api/types";
import { GroundTrackMap, type TrackSegments } from "./components/GroundTrackMap";
import { SatelliteList } from "./components/SatelliteList";
import { PassTimeline } from "./components/PassTimeline";
import { PassTable } from "./components/PassTable";
import { AltitudeChart } from "./components/AltitudeChart";
import { useNow, usePolling } from "./hooks/usePolling";
import { satelliteColor, type RGB } from "./lib/colors";
import { splitAntimeridian, type LonLat } from "./lib/geo";
import { utcDateTime, utcTime } from "./lib/format";
import { PlanWorkspace } from "./planning/PlanWorkspace";
import { useOperator } from "./hooks/useOperator";
import { clockSpeed, simNowMs, syncClock } from "./lib/clock";
import { OperationsView } from "./operations/OperationsView";
import { MapErrorBoundary } from "./components/MapErrorBoundary";

const POSITION_POLL_MS = 5_000;
const PLAN_POLL_MS = 60_000;
const TRACK_PAST_MIN = 45;
const TRACK_FUTURE_MIN = 150;
const PLAN_PAST_H = 1;
const PLAN_HOURS = 13;

export default function App() {
  const now = useNow(1000);
  const [selectedId, setSelectedId] = useState<number>();
  const [tab, setTab] = useState<"monitor" | "plan" | "ops">("monitor");
  const [operator, setOperator] = useOperator();
  const [focusPlanId, setFocusPlanId] = useState<string>();
  const [speed, setSpeed] = useState(1);
  const [dataSource, setDataSource] = useState<string>();

  // Keep every view on the server's (possibly accelerated) clock.
  useEffect(() => {
    const sync = () =>
      syncClock(async () => {
        const c = await api.clock();
        setDataSource(c.dataSource);
        return c;
      }).then(() => setSpeed(clockSpeed()));
    void sync();
    const id = setInterval(sync, 60_000);
    return () => clearInterval(id);
  }, []);

  const fleet = usePolling((signal) => api.satellites(signal), POSITION_POLL_MS);
  const stations = usePolling((signal) => api.groundStations(signal), 10 * PLAN_POLL_MS);
  const passes = usePolling(
    (signal) => api.passes({ start: new Date(simNowMs() - PLAN_PAST_H * 3600_000), durationHours: PLAN_HOURS }, signal),
    PLAN_POLL_MS,
  );

  const limits = usePolling((signal) => api.limits(signal), 10 * PLAN_POLL_MS);
  const satellites = useMemo(() => fleet.data ?? [], [fleet.data]);
  const idsKey = satellites.map((s) => s.noradId).join(",");

  // Ground tracks for the whole fleet. Refresh often enough that the drawn
  // future never shrinks by more than ~5 simulated minutes, whatever the
  // simulation speed (once a minute at real time, every 10 s at ×30).
  const trackRefreshMs = Math.max(5_000, Math.min(PLAN_POLL_MS, (5 * 60_000) / speed));
  const tracks = usePolling(
    (signal) =>
      Promise.all(
        satellites.map((s) =>
          api.groundTrack(
            s.noradId,
            { start: new Date(simNowMs() - TRACK_PAST_MIN * 60_000), durationMin: TRACK_PAST_MIN + TRACK_FUTURE_MIN, stepSec: 30 },
            signal,
          ),
        ),
      ),
    trackRefreshMs,
    [idsKey],
  );

  // Select the first satellite once data arrives.
  useEffect(() => {
    if (selectedId === undefined && satellites.length > 0) setSelectedId(satellites[0]!.noradId);
  }, [satellites, selectedId]);

  const colorById = useMemo(() => new Map<number, RGB>(satellites.map((s, i) => [s.noradId, satelliteColor(i)])), [satellites]);
  const colorOf = useCallback((id: number) => colorById.get(id) ?? satelliteColor(0), [colorById]);
  const mapSats = useMemo(() => satellites.map((sat) => ({ sat, color: colorOf(sat.noradId) })), [satellites, colorOf]);

  // Split tracks into past and future parts. Recomputed once a minute.
  const minute = Math.floor(now.getTime() / 60_000);
  const segments = useMemo(() => {
    const cut = minute * 60_000;
    const out = new Map<number, TrackSegments>();
    for (const t of tracks.data ?? []) out.set(t.noradId, splitTrack(t, cut));
    return out;
  }, [tracks.data, minute]);

  const selected = satellites.find((s) => s.noradId === selectedId);
  // What is actually drawn for the selected satellite, so the legend never lies.
  const trackSpan = useMemo(() => {
    const t = tracks.data?.find((x) => x.noradId === selectedId);
    if (!t?.points.length) return undefined;
    const cut = minute * 60_000;
    return {
      pastMin: Math.max(0, (cut - Date.parse(t.points[0]!.time)) / 60_000),
      futureMin: Math.max(0, (Date.parse(t.points[t.points.length - 1]!.time) - cut) / 60_000),
    };
  }, [tracks.data, selectedId, minute]);
  const selectedTrack = tracks.data?.find((t) => t.noradId === selectedId);
  const planStart = passes.data ? new Date(passes.data.start) : new Date(now.getTime() - PLAN_PAST_H * 3600_000);
  const planEnd = passes.data ? new Date(passes.data.end) : new Date(planStart.getTime() + PLAN_HOURS * 3600_000);
  const selectedPasses = (passes.data?.passes ?? []).filter((p) => selectedId === undefined || p.satelliteId === selectedId);

  const error = fleet.error ?? passes.error ?? tracks.error ?? stations.error;

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <span className="logo" aria-hidden>◎</span>
          <div>
            <h1>Mission Planning Console</h1>
            <p className={dataSource?.startsWith("demo (") ? "warn" : undefined}>SAR constellation · {dataSource ?? "…"} orbit data</p>
          </div>
          <nav className="nav-tabs" aria-label="Views">
            <button type="button" aria-current={tab === "monitor" ? "page" : undefined} onClick={() => setTab("monitor")}>
              Monitor
            </button>
            <button type="button" aria-current={tab === "plan" ? "page" : undefined} onClick={() => setTab("plan")}>
              Planning
            </button>
            <button type="button" aria-current={tab === "ops" ? "page" : undefined} onClick={() => setTab("ops")}>
              Operations
            </button>
          </nav>
        </div>
        <div className="topbar-right">
          <label className="operator">
            Operator
            <input
              value={operator}
              onChange={(e) => setOperator(e.target.value.trim())}
              list="operators"
              id="operator-input"
              size={8}
              aria-label="Operator name"
            />
            <datalist id="operators">
              <option value="alice" />
              <option value="bob" />
              <option value="carol" />
            </datalist>
          </label>
          <span className={`status ${error ? "bad" : fleet.data ? "ok" : ""}`} role="status">
            {error ? `API error: ${error.message}` : fleet.updatedAt ? `Live · updated ${utcTime(fleet.updatedAt)}Z` : "Connecting…"}
          </span>
          {speed !== 1 && (
            <span className="sim-badge" title="Simulation clock: time runs faster than real time">
              SIM ×{speed}
            </span>
          )}
          <span className="clock" aria-label="UTC time">
            {utcTime(now)} <small>UTC</small>
          </span>
        </div>
      </header>

      {tab === "plan" ? (
        <PlanWorkspace operator={operator} now={now} focusPlanId={focusPlanId} />
      ) : tab === "ops" ? (
        <OperationsView
          operator={operator}
          now={now}
          onOpenPlan={(id) => {
            setFocusPlanId(id);
            setTab("plan");
          }}
        />
      ) : (
      <>
      <aside className="sidebar">
        <h2>Fleet ({satellites.length})</h2>
        {fleet.loading && !fleet.data && <p className="empty">Loading satellites…</p>}
        <SatelliteList
          satellites={mapSats}
          passes={passes.data?.passes ?? []}
          selectedId={selectedId}
          onSelect={setSelectedId}
          now={now}
          warnHours={limits.data?.tleWarnHours}
          staleHours={limits.data?.tleStaleHours}
        />
        {selected && (
          <section className="details" aria-label="Selected satellite details">
            <h2>{selected.name}</h2>
            <dl>
              <dt>Inclination</dt>
              <dd>{selected.inclinationDeg.toFixed(2)}°</dd>
              <dt>Period</dt>
              <dd>{selected.periodMinutes.toFixed(1)} min</dd>
              <dt>Speed</dt>
              <dd>{selected.position.speedKmS?.toFixed(2)} km/s</dd>
              <dt>TLE epoch</dt>
              <dd>{utcDateTime(selected.epoch)}</dd>
            </dl>
            <pre className="tle" aria-label="Two-line element set">
              {selected.tle.line1}
              {"\n"}
              {selected.tle.line2}
            </pre>
          </section>
        )}
      </aside>

      <main className="main">
        <MapErrorBoundary>
          <GroundTrackMap
            satellites={mapSats}
            tracks={segments}
            stations={stations.data ?? []}
            selectedId={selectedId}
            onSelect={setSelectedId}
            now={now}
            trackSpan={trackSpan}
            tleWarnHours={limits.data?.tleWarnHours}
            tleStaleHours={limits.data?.tleStaleHours}
          />
        </MapErrorBoundary>

        <section className="panel timeline-panel">
          <div className="panel-head">
            <h2>Contact plan</h2>
            <span className="hint">
              {utcDateTime(planStart)} – {utcDateTime(planEnd)} · click a bar to select
            </span>
          </div>
          <PassTimeline
            stations={stations.data ?? []}
            passes={passes.data?.passes ?? []}
            colorOf={colorOf}
            start={planStart}
            end={planEnd}
            now={now}
            selectedId={selectedId}
            onSelect={setSelectedId}
          />
        </section>

        <div className="panel-row">
          <section className="panel">
            <div className="panel-head">
              <h2>Upcoming contacts{selected ? ` · ${selected.name}` : ""}</h2>
            </div>
            <PassTable passes={selectedPasses} colorOf={colorOf} now={now} />
          </section>
          <section className="panel">
            <div className="panel-head">
              <h2>Altitude profile{selected ? ` · ${selected.name}` : ""}</h2>
            </div>
            <AltitudeChart points={selectedTrack?.points ?? []} color={colorOf(selectedId ?? 0)} now={now} />
          </section>
        </div>
      </main>
      </>
      )}
    </div>
  );
}

/** Splits a track into antimeridian-safe past and future segments around `cutMs`. */
export function splitTrack(track: GroundTrack, cutMs: number): TrackSegments {
  const past: LonLat[] = [];
  const future: LonLat[] = [];
  for (const p of track.points) {
    const pt: LonLat = [p.lon, p.lat];
    if (new Date(p.time).getTime() <= cutMs) past.push(pt);
    else {
      // Start the future line at the last past point so there is no gap.
      if (future.length === 0 && past.length > 0) future.push(past[past.length - 1]!);
      future.push(pt);
    }
  }
  return { past: splitAntimeridian(past), future: splitAntimeridian(future) };
}

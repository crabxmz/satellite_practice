import { useMemo, useState } from "react";

import { api } from "../api/client";
import type { Fault, FaultKind, FaultSpec } from "../api/planTypes";
import type { GroundStation } from "../api/types";
import { clockSpeed, simNowMs } from "../lib/clock";
import { faultLabel } from "../lib/faults";
import { utcTime } from "../lib/format";
import type { TimelineSatellite } from "../planning/PlanTimeline";

interface Props {
  operator: string;
  catalog: FaultSpec[];
  faults: Fault[];
  stations: GroundStation[];
  satellites: TimelineSatellite[];
  onNotice: (n: { kind: "ok" | "error"; text: string }) => void;
  onChanged: () => void;
}

const DURATIONS: [number, string][] = [
  [0, "until resolved"],
  [30, "30 min"],
  [60, "1 h"],
  [120, "2 h"],
  [240, "4 h"],
  [480, "8 h"],
];

/**
 * Fault log and injection. Each catalog entry has its detection signal,
 * effect and runbook. Injected faults behave exactly like reported ones:
 * the simulator applies their effect, validation marks affected plans, and
 * the monitor raises alerts.
 */
export function FaultPanel({ operator, catalog, faults, stations, satellites, onNotice, onChanged }: Props) {
  const [kind, setKind] = useState<FaultKind>("station_outage");
  const spec = catalog.find((c) => c.kind === kind) ?? catalog[0];
  const [station, setStation] = useState("");
  const [sat, setSat] = useState(0);
  const [startMin, setStartMin] = useState(0);
  const [duration, setDuration] = useState(120);
  const [magnitude, setMagnitude] = useState<number>();
  const [reason, setReason] = useState("");

  const st = station || stations[0]?.id || "";
  const satId = sat || satellites[0]?.id || 0;
  const mag = magnitude ?? spec?.magnitudeDefault;
  const open = useMemo(() => faults.filter((f) => f.status === "active" || f.status === "scheduled"), [faults]);
  const closed = useMemo(() => faults.filter((f) => f.status !== "active" && f.status !== "scheduled").slice(0, 6), [faults]);
  const where = (f: Fault) =>
    f.stationId ? (stations.find((s) => s.id === f.stationId)?.name ?? f.stationId) : f.satelliteId ? (satellites.find((s) => s.id === f.satelliteId)?.name ?? f.satelliteId) : "ground system";

  const run = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      onNotice({ kind: "ok", text: ok });
      onChanged();
    } catch (err) {
      onNotice({ kind: "error", text: (err as Error).message });
    }
  };

  if (!spec) return null;
  return (
    <section className="sim-controls fault-panel" aria-label="Faults">
      <h2>Faults ({open.length} open)</h2>
      <ul className="fault-list" aria-label="Open faults">
        {open.map((f) => {
          const s = catalog.find((c) => c.kind === f.kind);
          return (
            <li key={f.id} className={`${s?.severity ?? "warning"} ${f.status}`}>
              <div className="fault-head">
                <strong>{faultLabel(f)}</strong> · {String(where(f))}
                <span className="fault-time">
                  {f.status === "scheduled" ? "from" : "since"} {utcTime(f.from).slice(0, 5)}Z{f.end ? ` → ${utcTime(f.end).slice(0, 5)}Z` : " · open-ended"}
                </span>
              </div>
              {f.reason && <div className="fault-reason">{f.reason}</div>}
              {s && (
                <details>
                  <summary>Runbook</summary>
                  <ol>
                    {s.runbook.map((step, i) => (
                      <li key={i}>{step}</li>
                    ))}
                  </ol>
                </details>
              )}
              {f.kind !== "ephemeris_error" && (
                <button type="button" className="btn small" disabled={!operator} onClick={() => run(() => api.resolveFault(operator, f.id), `${faultLabel(f)} resolved`)}>
                  Resolve
                </button>
              )}
            </li>
          );
        })}
        {open.length === 0 && <li className="none">No open faults.</li>}
      </ul>
      {closed.length > 0 && (
        <details className="fault-history">
          <summary>Recent history ({closed.length})</summary>
          <ul>
            {closed.map((f) => (
              <li key={f.id}>
                {faultLabel(f)} · {String(where(f))} · {f.status}
                {f.resolvedBy ? ` by ${f.resolvedBy}` : ""}
              </li>
            ))}
          </ul>
        </details>
      )}

      <h3>Inject a fault (training)</h3>
      <p className="hint">Simulation clock ×{clockSpeed()}. The 10 most common fault types, most frequent first.</p>
      <div className="form-grid">
        <select aria-label="Fault type" value={kind} onChange={(e) => { setKind(e.target.value as FaultKind); setMagnitude(undefined); }} className="span2">
          {catalog.map((c) => (
            <option key={c.kind} value={c.kind}>
              {c.title}
            </option>
          ))}
        </select>
        {spec.scope === "station" && (
          <select aria-label="Station" value={st} onChange={(e) => setStation(e.target.value)}>
            {stations.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        )}
        {spec.scope === "satellite" && (
          <select aria-label="Satellite" value={satId} onChange={(e) => setSat(Number(e.target.value))}>
            {satellites.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        )}
        {!spec.instant && (
          <select aria-label="Fault start" value={startMin} onChange={(e) => setStartMin(Number(e.target.value))}>
            {[0, 15, 30, 60, 120].map((m) => (
              <option key={m} value={m}>
                {m === 0 ? "from now" : `in ${m} min`}
              </option>
            ))}
          </select>
        )}
        {!spec.instant && (
          <select aria-label="Fault duration" value={duration} onChange={(e) => setDuration(Number(e.target.value))}>
            {DURATIONS.map(([m, l]) => (
              <option key={m} value={m}>
                {l}
              </option>
            ))}
          </select>
        )}
        {spec.magnitudeLabel && (
          <label className="inline span2">
            {spec.magnitudeLabel}
            <input
              type="number"
              aria-label={`Fault ${spec.magnitudeLabel}`}
              value={mag}
              step={spec.magnitudeUnit === "s" ? 1 : 0.05}
              min={spec.magnitudeMin}
              max={spec.magnitudeMax}
              onChange={(e) => setMagnitude(Number(e.target.value))}
            />
            {spec.magnitudeUnit}
          </label>
        )}
        <input aria-label="Reason" placeholder="reason (optional)" value={reason} onChange={(e) => setReason(e.target.value)} className="span2" />
      </div>
      <p className="fault-effect">
        <strong>Effect:</strong> {spec.effect}
      </p>
      <button
        type="button"
        className="btn"
        disabled={!operator}
        title={operator ? spec.detection : "Sign in first"}
        onClick={() =>
          run(
            () =>
              api.injectFault(operator, {
                kind,
                stationId: spec.scope === "station" ? st : undefined,
                satelliteId: spec.scope === "satellite" ? satId : undefined,
                from: spec.instant ? undefined : new Date(simNowMs() + startMin * 60_000),
                durationMinutes: spec.instant ? 0 : duration,
                magnitude: spec.magnitudeLabel ? mag : undefined,
                reason: reason || undefined,
              }),
            `${spec.title} injected`,
          )
        }
      >
        Inject fault
      </button>
    </section>
  );
}

import { useEffect, useMemo, useState } from "react";

import { api } from "../api/client";
import type { Attention, Execution, ExecEvent, PlanSummary } from "../api/planTypes";
import type { GroundStation } from "../api/types";
import { usePolling } from "../hooks/usePolling";
import { clockSpeed, simNowMs } from "../lib/clock";
import { satelliteColor } from "../lib/colors";
import { utcDateTime, utcTime } from "../lib/format";
import { PlanTimeline, type TimelineSatellite } from "../planning/PlanTimeline";
import { useTimelineView, ZoomControls } from "../planning/useTimelineView";

const EXEC_POLL_MS = 3_000;
const STATE_ORDER = ["completed", "in_progress", "on_board", "planned", "failed", "missed", "cancelled"] as const;

interface Props {
  operator: string;
  now: Date;
  /** Opens a plan in the Planning view (used after creating a recovery revision). */
  onOpenPlan: (planId: string) => void;
}

/**
 * Operations: what is actually happening to the registered plan. Telemetry
 * (uplink acknowledgements, execution reports, anomalies) is reconciled
 * against the plan. Anything that needs a human comes first, with the
 * recovery action next to it.
 */
export function OperationsView({ operator, now, onOpenPlan }: Props) {
  const plans = usePolling((s) => api.plans(s), 10_000);
  const fleet = usePolling((s) => api.satellites(s), 60_000);
  const stationsQ = usePolling((s) => api.groundStations(s), 600_000);
  const targetsQ = usePolling((s) => api.targets(s), 600_000);

  const registered = useMemo(() => (plans.data ?? []).filter((p) => p.registrationId), [plans.data]);
  const [planId, setPlanId] = useState<string>();
  useEffect(() => {
    if (planId || registered.length === 0) return;
    setPlanId((registered.find((p) => p.status === "registered") ?? registered[0])!.id);
  }, [registered, planId]);

  const planQ = usePolling((s) => (planId ? api.plan(planId, s) : Promise.resolve(undefined)), 10_000, [planId]);
  const execQ = usePolling((s) => (planId ? api.execution(planId, s) : Promise.resolve(undefined)), EXEC_POLL_MS, [planId]);
  const plan = planQ.data?.id === planId ? planQ.data : undefined;
  const exec = execQ.data?.planId === planId ? execQ.data : undefined;

  const [selected, setSelected] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "error"; text: string }>();
  const { view, setView, setSpan, pan, reveal, spanHours } = useTimelineView(plan);

  const satellites: TimelineSatellite[] = useMemo(
    () => (fleet.data ?? []).map((s, i) => ({ id: s.noradId, name: s.name, color: satelliteColor(i) })),
    [fleet.data],
  );
  const nameOf = (id?: number) => satellites.find((s) => s.id === id)?.name ?? (id ? String(id) : "—");
  const stations = useMemo(() => new Map((stationsQ.data ?? []).map((s) => [s.id, s])), [stationsQ.data]);
  const targets = useMemo(() => new Map((targetsQ.data ?? []).map((t) => [t.id, t])), [targetsQ.data]);
  const summary = registered.find((p) => p.id === planId);

  const focus = (activityId: string) => {
    setSelected(activityId);
    const a = plan?.activities.find((x) => x.id === activityId);
    if (a) reveal(Date.parse(a.start));
  };

  const recover = async () => {
    if (!planId) return;
    setBusy(true);
    try {
      const rev = await api.revise(operator, planId);
      onOpenPlan(rev.id);
    } catch (err) {
      setNotice({ kind: "error", text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="plan-ws">
      <aside className="sidebar">
        <AttentionPanel
          exec={exec}
          summary={summary}
          operator={operator}
          busy={busy}
          onRecover={recover}
          onFocus={focus}
          onOpenPlan={onOpenPlan}
          plans={plans.data ?? []}
        />
        <SimulationControls operator={operator} stations={stationsQ.data ?? []} satellites={satellites} onNotice={setNotice} />
      </aside>

      <main className="main">
        <section className="panel plan-header" aria-label="Executing plan">
          <div className="plan-row">
            <label className="plan-select">
              <span className="sr-only">Registered plan</span>
              <select value={planId ?? ""} onChange={(e) => setPlanId(e.target.value)}>
                {registered.length === 0 && <option value="">No registered plans</option>}
                {registered.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.id} · {p.name} · rev {p.revision} · {p.status}
                  </option>
                ))}
              </select>
            </label>
            {summary && <span className={`status-badge ${summary.status}`}>{summary.status}</span>}
            {summary && (
              <span className="hint">
                {summary.registrationId} · registered by {summary.registeredBy} {summary.registeredAt && utcDateTime(summary.registeredAt)}
              </span>
            )}
            <span className="spacer" />
            {exec && <span className="hint">telemetry as of {utcTime(exec.asOf)}Z</span>}
          </div>
          {exec && (
            <div className="plan-row">
              {STATE_ORDER.filter((s) => exec.summary[s]).map((s) => (
                <span key={s} className={`chip state ${s}`}>
                  {exec.summary[s]} {s.replace("_", " ")}
                </span>
              ))}
            </div>
          )}
          {notice && (
            <div className={`notice ${notice.kind}`} role={notice.kind === "error" ? "alert" : "status"}>
              <span>{notice.text}</span>
              <button type="button" aria-label="Dismiss" onClick={() => setNotice(undefined)}>
                ×
              </button>
            </div>
          )}
          {registered.length === 0 && plans.data && <p className="empty">Nothing is executing. Approve and register a plan in the Planning view.</p>}
        </section>

        {plan && view && (
          <section className="panel">
            <div className="panel-head">
              <h2>Execution timeline</h2>
              <ZoomControls spanHours={spanHours} setSpan={setSpan} pan={pan} />
              <span className="hint">✓ completed · ● on board · ▶ running · ✕ failed · ⊘ missed · 🔒 committed</span>
            </div>
            <PlanTimeline
              plan={plan}
              satellites={satellites}
              stations={stations}
              targets={targets}
              proposals={[]}
              severities={new Map()}
              selectedId={selected}
              onSelect={setSelected}
              editable={false}
              onMove={() => {}}
              now={now}
              view={view}
              onViewChange={setView}
              states={exec?.states}
            />
          </section>
        )}

        {exec && (
          <div className="plan-bottom">
            <section className="panel">
              <div className="panel-head">
                <h2>Telemetry & events</h2>
              </div>
              <EventLog events={exec.events} nameOf={nameOf} onFocus={focus} />
            </section>
            <section className="panel">
              <div className="panel-head">
                <h2>Uplink batches</h2>
              </div>
              <div className="table-scroll wide-table">
                <BatchTable exec={exec} nameOf={nameOf} stations={stations} onFocus={focus} />
              </div>
            </section>
          </div>
        )}
      </main>
    </div>
  );
}

function AttentionPanel({
  exec,
  summary,
  operator,
  busy,
  onRecover,
  onFocus,
  onOpenPlan,
  plans,
}: {
  exec: Execution | undefined;
  summary: PlanSummary | undefined;
  operator: string;
  busy: boolean;
  onRecover: () => void;
  onFocus: (id: string) => void;
  onOpenPlan: (id: string) => void;
  plans: PlanSummary[];
}) {
  const items = exec?.attention ?? [];
  const openRevision = summary && plans.find((p) => p.parentId === summary.id);
  const canRecover = summary?.status === "registered" && !!operator.trim();
  return (
    <section className="attention" aria-label="Needs attention">
      <h2>Needs attention ({items.length})</h2>
      {exec && items.length === 0 && <p className="ok-text big">✓ Everything is executing as planned.</p>}
      <ul className="attention-list">
        {items.map((a: Attention, i) => (
          <li key={i} className={a.severity}>
            <div className="att-head">
              <span className="sev">{a.severity === "error" ? "✕" : "!"}</span>
              <code>{a.code}</code>
            </div>
            <p>{a.message}</p>
            <div className="att-ids">
              {a.activityIds.slice(0, 6).map((id) => (
                <button key={id} type="button" className="id-chip" onClick={() => onFocus(id)}>
                  {id}
                </button>
              ))}
            </div>
          </li>
        ))}
      </ul>
      {items.some((a) => a.action === "revise") &&
        (openRevision ? (
          <button type="button" className="btn primary wide" onClick={() => onOpenPlan(openRevision.id)}>
            Open revision {openRevision.id} ({openRevision.status})
          </button>
        ) : (
          <button
            type="button"
            className="btn primary wide"
            disabled={busy || !canRecover}
            onClick={onRecover}
            title={canRecover ? "Committed activities are locked; everything later can be re-planned" : "Only registered plans can be revised"}
          >
            Create recovery revision
          </button>
        ))}
    </section>
  );
}

function EventLog({ events, nameOf, onFocus }: { events: ExecEvent[]; nameOf: (id?: number) => string; onFocus: (id: string) => void }) {
  const [problemsOnly, setProblemsOnly] = useState(false);
  const shown = problemsOnly ? events.filter((e) => e.severity) : events;
  return (
    <div className="event-log">
      <label className="toggle">
        <input type="checkbox" checked={problemsOnly} onChange={(e) => setProblemsOnly(e.target.checked)} /> problems only
      </label>
      <div className="table-scroll">
        <table className="audit-table events" aria-label="Event log">
          <tbody>
            {shown.map((e, i) => (
              <tr key={i} className={e.severity ?? "info"}>
                <td className="nowrap">{utcDateTime(e.time).replace(/Z$/, "")}:{utcTime(e.time).slice(6)}Z</td>
                <td className="nowrap">{e.satelliteId ? nameOf(e.satelliteId) : "SCS"}</td>
                <td className="detail">
                  {e.activityId ? (
                    <button type="button" className="link" onClick={() => onFocus(e.activityId!)}>
                      {e.message}
                    </button>
                  ) : (
                    e.message
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {shown.length === 0 && <p className="empty">No events.</p>}
      </div>
    </div>
  );
}

function BatchTable({ exec, nameOf, stations, onFocus }: { exec: Execution; nameOf: (id?: number) => string; stations: Map<string, GroundStation>; onFocus: (id: string) => void }) {
  return (
    <table className="cmd-table batches" aria-label="Uplink batches">
      <thead>
        <tr>
          <th>Uplink</th>
          <th>Satellite</th>
          <th>Station</th>
          <th>Pass end</th>
          <th className="num">Cmds</th>
          <th>State</th>
        </tr>
      </thead>
      <tbody>
        {exec.batches.map((b) => (
          <tr key={b.uplinkId} title={b.detail}>
            <td>
              <button type="button" className="link" onClick={() => onFocus(b.uplinkId)}>
                <code>{b.uplinkId}</code>
              </button>
            </td>
            <td>{nameOf(b.satelliteId)}</td>
            <td>{stations.get(b.stationId)?.name ?? b.stationId}</td>
            <td>{utcTime(b.end)}Z</td>
            <td className="num">{b.commands}</td>
            <td>
              <span className={`batch-state ${b.state}`}>{b.state.replace("_", " ")}</span>
              {b.detail && <div className="batch-detail">{b.detail}</div>}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/**
 * Training injects: the anomalies operators must handle, on demand. A real
 * system would receive these from station monitoring and flight dynamics.
 */
function SimulationControls({
  operator,
  stations,
  satellites,
  onNotice,
}: {
  operator: string;
  stations: GroundStation[];
  satellites: TimelineSatellite[];
  onNotice: (n: { kind: "ok" | "error"; text: string }) => void;
}) {
  const outages = usePolling((s) => api.outages(s), 5_000);
  const [station, setStation] = useState("");
  const [startMin, setStartMin] = useState(0);
  const [hours, setHours] = useState(2);
  const [reason, setReason] = useState("antenna drive failure");
  const [sat, setSat] = useState(0);
  const [shift, setShift] = useState(120);

  const st = station || stations[0]?.id || "";
  const satId = sat || satellites[0]?.id || 0;
  const run = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      onNotice({ kind: "ok", text: ok });
    } catch (err) {
      onNotice({ kind: "error", text: (err as Error).message });
    }
  };

  return (
    <section className="sim-controls" aria-label="Training injects">
      <h2>Training injects</h2>
      <p className="hint">Simulation clock ×{clockSpeed()}. Injected anomalies show up in telemetry and validation as real ones would.</p>

      <h3>Ground station outage</h3>
      <div className="form-grid">
        <select aria-label="Station" value={st} onChange={(e) => setStation(e.target.value)}>
          {stations.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
        <select aria-label="Outage start" value={startMin} onChange={(e) => setStartMin(Number(e.target.value))}>
          {[0, 15, 30, 60, 120].map((m) => (
            <option key={m} value={m}>
              {m === 0 ? "from now" : `in ${m} min`}
            </option>
          ))}
        </select>
        <select aria-label="Outage duration" value={hours} onChange={(e) => setHours(Number(e.target.value))}>
          {[0.5, 1, 2, 4, 8].map((h) => (
            <option key={h} value={h}>
              for {h} h
            </option>
          ))}
        </select>
        <input aria-label="Reason" value={reason} onChange={(e) => setReason(e.target.value)} />
      </div>
      <button
        type="button"
        className="btn"
        disabled={!st || !operator.trim()}
        onClick={() =>
          run(async () => {
            const from = new Date(simNowMs() + startMin * 60_000);
            await api.addOutage(operator, { stationId: st, from, to: new Date(from.getTime() + hours * 3600_000), reason });
          }, `Outage declared at ${stations.find((s) => s.id === st)?.name ?? st}`)
        }
      >
        Declare outage
      </button>
      <ul className="outage-list">
        {(outages.data ?? []).map((o) => (
          <li key={o.id}>
            <span>
              <strong>{stations.find((s) => s.id === o.stationId)?.name ?? o.stationId}</strong> {utcTime(o.from).slice(0, 5)}–{utcTime(o.to).slice(0, 5)}Z · {o.reason}
            </span>
            <button type="button" className="btn small" onClick={() => run(() => api.removeOutage(operator, o.id), `Outage ${o.id} cleared`)}>
              Clear
            </button>
          </li>
        ))}
      </ul>

      <h3>Orbit determination update</h3>
      <div className="form-grid">
        <select aria-label="Satellite" value={satId} onChange={(e) => setSat(Number(e.target.value))}>
          {satellites.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
        <label className="inline">
          along-track
          <input type="number" aria-label="Along-track shift in seconds" value={shift} step={10} onChange={(e) => setShift(Number(e.target.value))} /> s
        </label>
      </div>
      <button
        type="button"
        className="btn"
        disabled={!satId || !operator.trim()}
        onClick={() => run(() => api.orbitUpdate(operator, satId, shift), `New elements for ${satellites.find((s) => s.id === satId)?.name}: every prediction moved by ${shift} s`)}
      >
        Apply orbit update
      </button>
    </section>
  );
}

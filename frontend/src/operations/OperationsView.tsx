import { useEffect, useMemo, useState } from "react";

import { api } from "../api/client";
import type { Attention, Execution, ExecEvent, PlanSummary } from "../api/planTypes";
import type { GroundStation } from "../api/types";
import { usePolling } from "../hooks/usePolling";
import { satelliteColor } from "../lib/colors";
import { utcDateTime, utcTime } from "../lib/format";
import { PlanTimeline, type TimelineSatellite } from "../planning/PlanTimeline";
import { useTimelineView, ZoomControls } from "../planning/useTimelineView";
import { FaultPanel } from "./FaultPanel";
import type { Alert, SpacecraftState } from "../api/planTypes";

const EXEC_POLL_MS = 3_000;
const STATE_ORDER = ["completed", "degraded", "in_progress", "on_board", "planned", "failed", "missed", "cancelled"] as const;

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
  const [tick, setTick] = useState(0); // bumps polling after a change
  const faultsQ = usePolling((s) => api.faults(s), 5_000, [tick]);
  const catalogQ = usePolling((s) => api.faultCatalog(s), 3_600_000);
  const craftQ = usePolling((s) => api.spacecraft(s), 5_000, [tick]);
  const alertsQ = usePolling((s) => api.alerts(s), 5_000, [tick]);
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

  // "ACQ Tokyo Bay port 10:55" instead of an opaque activity ID.
  const describe = (id: string) => {
    const a = plan?.activities.find((x) => x.id === id);
    if (!a) return id;
    const at = utcTime(a.start).slice(0, 5);
    if (a.type === "imaging") return `ACQ ${targets.get(a.targetId ?? "")?.name ?? a.targetId} ${at}`;
    return `${a.type === "uplink" ? "UL" : "DL"} ${a.stationId ?? ""} ${at}`;
  };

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
          describe={describe}
          onOpenPlan={onOpenPlan}
          plans={plans.data ?? []}
          onResolve={async (faultId) => {
            try {
              await api.resolveFault(operator, faultId);
              setNotice({ kind: "ok", text: `Fault ${faultId} resolved` });
              setTick((t) => t + 1);
            } catch (err) {
              setNotice({ kind: "error", text: (err as Error).message });
            }
          }}
        />
        <AlertList
          planId={planId}
          alerts={alertsQ.data ?? []}
          operator={operator}
          onAck={async (id) => {
            try {
              await api.ackAlert(operator, id);
              setTick((t) => t + 1);
            } catch (err) {
              setNotice({ kind: "error", text: (err as Error).message });
            }
          }}
        />
        <FaultPanel
          operator={operator}
          catalog={catalogQ.data ?? []}
          faults={faultsQ.data ?? []}
          stations={stationsQ.data ?? []}
          satellites={satellites}
          onNotice={setNotice}
          onChanged={() => setTick((t) => t + 1)}
        />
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
          {craftQ.data && <SpacecraftStrip states={craftQ.data} nameOf={nameOf} />}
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
              faults={faultsQ.data}
            />
          </section>
        )}

        {exec && (
          <div className="plan-bottom ops-bottom">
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
  describe,
  onOpenPlan,
  plans,
  onResolve,
}: {
  describe: (id: string) => string;
  exec: Execution | undefined;
  summary: PlanSummary | undefined;
  operator: string;
  busy: boolean;
  onRecover: () => void;
  onFocus: (id: string) => void;
  onOpenPlan: (id: string) => void;
  plans: PlanSummary[];
  onResolve: (faultId: string) => void;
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
            {a.runbook && a.runbook.length > 0 && (
              <details className="runbook">
                <summary>Runbook ({a.runbook.length} steps)</summary>
                <ol>
                  {a.runbook.map((step, k) => (
                    <li key={k}>{step}</li>
                  ))}
                </ol>
              </details>
            )}
            {a.action === "resolve_fault" && a.faultId && (
              <button type="button" className="btn small" disabled={!operator} onClick={() => onResolve(a.faultId!)}>
                Mark fault resolved
              </button>
            )}
            <AffectedList ids={a.activityIds} describe={describe} onFocus={onFocus} />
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

/** Latest telemetry per satellite: mode, recorder fill, command table, clock, payload. */
function SpacecraftStrip({ states, nameOf }: { states: SpacecraftState[]; nameOf: (id?: number) => string }) {
  return (
    <div className="craft-strip" aria-label="Spacecraft telemetry">
      {states.map((s) => {
        const pct = s.capacityMB ? Math.round((100 * s.storageMB) / s.capacityMB) : 0;
        const bad = s.mode === "SAFE" || !s.payloadOk;
        const slots = s.commandSlots ?? 0;
        const cmdPct = slots ? Math.round((100 * (s.commandsOnBoard ?? 0)) / slots) : 0;
        return (
          <div key={s.satelliteId} className={`craft${bad ? " bad" : ""}${s.stale ? " stale" : ""}`} title={s.stale ? `Stale: last telemetry ${utcTime(s.asOf)}Z` : `As of ${utcTime(s.asOf)}Z`}>
            <strong>{nameOf(s.satelliteId)}</strong>
            <span className={`mode ${s.mode.toLowerCase()}`}>{s.mode}</span>
            <span className={pct > 80 ? "warn" : undefined}>
              REC {(s.storageMB / 1000).toFixed(1)}/{(s.capacityMB / 1000).toFixed(0)} GB
            </span>
            {slots > 0 && (
              <span className={cmdPct > 80 ? "warn" : undefined} title="On-board time-tagged command table">
                CMD {s.commandsOnBoard ?? 0}/{slots}
              </span>
            )}
            {Math.abs(s.clockOffsetSec) > 0 && <span className="warn">CLK {s.clockOffsetSec > 0 ? "+" : ""}{s.clockOffsetSec}s</span>}
            {!s.payloadOk && <span className="bad-text">PAYLOAD</span>}
            {s.stale && <span className="warn">STALE</span>}
          </div>
        );
      })}
    </div>
  );
}

/** Alerts raised by the background monitor, newest first. */
/** Affected activities as readable chips; long lists collapse behind "+N more". */
function AffectedList({ ids, describe, onFocus }: { ids: string[]; describe: (id: string) => string; onFocus: (id: string) => void }) {
  const [all, setAll] = useState(false);
  if (ids.length === 0) return null;
  const shown = all ? ids : ids.slice(0, 6);
  return (
    <div className="att-ids" aria-label={`${ids.length} affected activities`}>
      {shown.map((id) => (
        <button key={id} type="button" className="id-chip" title={id} onClick={() => onFocus(id)}>
          {describe(id)}
        </button>
      ))}
      {ids.length > 6 && (
        <button type="button" className="id-chip more" onClick={() => setAll(!all)}>
          {all ? "show less" : `+${ids.length - 6} more`}
        </button>
      )}
    </div>
  );
}

/** Alerts for the plan on screen (plus ones not tied to a plan); other plans' alerts are one click away. */
function AlertList({ alerts, planId, operator, onAck }: { alerts: Alert[]; planId?: string; operator: string; onAck: (id: number) => void }) {
  const [everyPlan, setEveryPlan] = useState(false);
  if (alerts.length === 0) return null;
  const mine = alerts.filter((a) => !a.planId || a.planId === planId);
  const others = alerts.filter((a) => !a.ackedBy).length - mine.filter((a) => !a.ackedBy).length;
  const list = everyPlan ? alerts : mine;
  const open = list.filter((a) => !a.ackedBy);
  return (
    <section className="alerts" aria-label="Alerts">
      <h2>
        Alerts{everyPlan || !planId ? "" : ` · ${planId}`} ({open.length} unacknowledged)
      </h2>
      {planId && (others > 0 || everyPlan) && (
        <button type="button" className="link-btn" onClick={() => setEveryPlan(!everyPlan)}>
          {everyPlan ? `Only ${planId}` : `+ ${others} unacknowledged on other plans`}
        </button>
      )}
      {list.length === 0 && <p className="hint">No alerts for this plan.</p>}
      <ul className="alert-list">
        {list.slice(0, 8).map((a) => (
          <li key={a.id} className={`${a.severity}${a.ackedBy ? " acked" : ""}`}>
            <span className="alert-time">{utcTime(a.time).slice(0, 5)}Z</span> <code>{a.code}</code> {a.planId}
            <div className="alert-msg">{a.message}</div>
            {a.ackedBy ? (
              <span className="hint">acknowledged by {a.ackedBy}</span>
            ) : (
              <button type="button" className="btn small" disabled={!operator} onClick={() => onAck(a.id)}>
                Acknowledge
              </button>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

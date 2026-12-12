import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { ApiError, api } from "../api/client";
import type { Activity, Change, CommandSequence, NewActivity, Opportunity, PlanView, Proposal } from "../api/planTypes";
import { usePolling } from "../hooks/usePolling";
import { satelliteColor, type RGB } from "../lib/colors";
import { formatDuration, utcDateTime } from "../lib/format";
import { simNowMs } from "../lib/clock";
import { Inspector } from "./Inspector";
import { OrderPanel } from "./OrderPanel";
import { CommandTable, HistoryPanel, IssuesPanel, StorageChart } from "./Panels";
import { PlanTimeline, type Highlight, type TimelineSatellite } from "./PlanTimeline";
import { planActions, plannedOrders, severityByActivity } from "./rules";
import { useTimelineView, ZoomControls } from "./useTimelineView";
import { faultLabel, relevantFaults } from "../lib/faults";
import type { Fault } from "../api/planTypes";

type Tab = "issues" | "commands" | "storage" | "history";
type Notice = { kind: "ok" | "error" | "info"; text: string };

const REFRESH_MS = 15_000;

interface Props {
  operator: string;
  now: Date;
  /** Opens this plan, e.g. a recovery revision created from the Operations view. */
  focusPlanId?: string;
}

export function PlanWorkspace({ operator, now, focusPlanId }: Props) {
  const plans = usePolling((s) => api.plans(s), REFRESH_MS);
  const faultsQ = usePolling((s) => api.faults(s), 10_000);
  const [orderTick, setOrderTick] = useState(0);
  // Order bindings change whenever any plan changes, so refresh with the open
  // plan's version and on a short timer for other operators' edits.
  const targetsQ = usePolling((s) => api.targets(s), 15_000, [orderTick]);
  const stationsQ = usePolling((s) => api.groundStations(s), 10 * 60_000);
  const fleetQ = usePolling((s) => api.satellites(s), 60_000);

  const [planId, setPlanId] = useState<string>();
  const [plan, setPlan] = useState<PlanView>();
  const [selected, setSelected] = useState<string>();
  const [proposals, setProposals] = useState<Proposal[]>([]);
  const [tab, setTab] = useState<Tab>("issues");
  const [notice, setNotice] = useState<Notice>();
  const [busy, setBusy] = useState(false);
  const [target, setTarget] = useState<string>();
  const [opps, setOpps] = useState<Opportunity[]>();
  const [oppsLoading, setOppsLoading] = useState(false);
  const [hoverOpp, setHoverOpp] = useState<Opportunity>();
  const [commands, setCommands] = useState<CommandSequence>();
  const [diff, setDiff] = useState<Change[]>();
  const [creating, setCreating] = useState(false);

  useEffect(() => {
    if (focusPlanId) setPlanId(focusPlanId);
  }, [focusPlanId]);

  // Pick a plan once the list arrives: prefer an open draft.
  useEffect(() => {
    if (planId || !plans.data?.length) return;
    setPlanId((plans.data.find((p) => p.status === "draft") ?? plans.data[0])!.id);
  }, [plans.data, planId]);

  // Load the selected plan, then poll it so edits by other operators show up.
  const planRef = useRef<PlanView>();
  planRef.current = plan;
  const busyRef = useRef(false);
  busyRef.current = busy;
  const load = useCallback(
    async (id: string, announceChanges: boolean) => {
      try {
        const v = await api.plan(id);
        const prev = planRef.current;
        if (announceChanges && prev?.id === v.id && v.version !== prev.version && v.updatedBy !== operator) {
          setNotice({ kind: "info", text: `${v.updatedBy} changed this plan (now v${v.version}). The view has been refreshed.` });
        }
        setPlan(v);
      } catch (err) {
        setNotice({ kind: "error", text: (err as Error).message });
      }
    },
    [operator],
  );
  useEffect(() => {
    if (!planId) return;
    setPlan(undefined);
    setSelected(undefined);
    setProposals([]);
    void load(planId, false);
    const t = setInterval(() => !busyRef.current && void load(planId, true), REFRESH_MS);
    return () => clearInterval(t);
  }, [planId, load]);

  // Commands and diff follow the plan version.
  const versionKey = plan ? `${plan.id}@${plan.version}` : "";
  // An edit to the open plan can bind or unbind orders: refresh the order book.
  useEffect(() => setOrderTick((t) => t + 1), [versionKey]);
  useEffect(() => {
    if (!plan) return;
    const ctrl = new AbortController();
    setCommands(undefined);
    api.commands(plan.id, ctrl.signal).then(setCommands, () => {});
    if (plan.parentId) api.diff(plan.id, ctrl.signal).then((d) => setDiff(d.changes), () => {});
    else setDiff(undefined);
    return () => ctrl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [versionKey]);

  // Opportunities for the selected order over the rest of the plan window.
  useEffect(() => {
    if (!plan || !target) return;
    const ctrl = new AbortController();
    const start = new Date(Math.max(Date.parse(plan.start), simNowMs()));
    const hours = Math.max(1, Math.floor((Date.parse(plan.end) - start.getTime()) / 3600_000));
    setOpps(undefined);
    setOppsLoading(true);
    api
      .opportunities(target, start, hours, ctrl.signal)
      .then(setOpps, (e: Error) => e.name !== "AbortError" && setNotice({ kind: "error", text: e.message }))
      .finally(() => setOppsLoading(false));
    return () => ctrl.abort();
  }, [plan?.id, target]); // eslint-disable-line react-hooks/exhaustive-deps

  const { view, setView, setSpan, pan, reveal, spanHours } = useTimelineView(plan);

  // --- derived ---------------------------------------------------------------
  const actions = planActions(plan, operator, now);
  const satellites: TimelineSatellite[] = useMemo(
    () => (fleetQ.data ?? []).map((s, i) => ({ id: s.noradId, name: s.name, color: satelliteColor(i) })),
    [fleetQ.data],
  );
  const colorOf = useCallback((id: number): RGB => satellites.find((s) => s.id === id)?.color ?? [180, 180, 180], [satellites]);
  const nameOf = useCallback((id: number) => satellites.find((s) => s.id === id)?.name ?? String(id), [satellites]);
  const targets = useMemo(() => new Map((targetsQ.data ?? []).map((t) => [t.id, t])), [targetsQ.data]);
  const stations = useMemo(() => new Map((stationsQ.data ?? []).map((s) => [s.id, s])), [stationsQ.data]);
  const severities = useMemo(() => severityByActivity(plan?.validation.issues ?? []), [plan]);
  const selectedActivity = plan?.activities.find((a) => a.id === selected);
  const highlight: Highlight | undefined = hoverOpp ? { satelliteId: hoverOpp.satelliteId, start: hoverOpp.start, end: hoverOpp.end } : undefined;

  // --- mutations ---------------------------------------------------------------
  const mutate = async (fn: () => Promise<PlanView>, success?: string): Promise<PlanView | undefined> => {
    setBusy(true);
    try {
      const v = await fn();
      setPlan(v);
      if (success) setNotice({ kind: "ok", text: success });
      return v;
    } catch (err) {
      if (err instanceof ApiError && err.code === "version_conflict" && plan) {
        await load(plan.id, false);
        setNotice({ kind: "info", text: "Someone else changed this plan first. The latest version is loaded; please re-apply your change." });
      } else if (err instanceof ApiError && (err.code === "approval_blocked" || err.code === "registration_blocked")) {
        setTab("issues");
        setNotice({ kind: "error", text: err.message });
      } else {
        setNotice({ kind: "error", text: (err as Error).message });
      }
      return undefined;
    } finally {
      setBusy(false);
    }
  };

  const addOpportunity = async (o: Opportunity) => {
    if (!plan) return;
    const before = new Set(plan.activities.map((a) => a.id));
    const t = targets.get(o.targetId);
    const v = await mutate(
      () =>
        api.addActivities(operator, plan.id, plan.version, [
          { type: "imaging", satelliteId: o.satelliteId, targetId: o.targetId, mode: t?.mode, start: o.suggestedStart, end: o.suggestedEnd },
        ]),
      `Added ${t?.name ?? o.targetId} acquisition on ${o.satelliteName}`,
    );
    const added = v?.activities.find((a) => !before.has(a.id));
    if (added) focus(added);
  };

  const move = (a: Activity, start: Date, end: Date) => {
    if (!plan) return;
    void mutate(() => api.moveActivity(operator, plan.id, plan.version, a.id, start, end));
  };

  const remove = (a: Activity) => {
    if (!plan) return;
    setSelected(undefined);
    void mutate(() => api.deleteActivity(operator, plan.id, plan.version, a.id), `Deleted ${a.type} ${a.id}`);
  };

  const propose = async () => {
    if (!plan) return;
    setBusy(true);
    try {
      const p = await api.proposeContacts(operator, plan.id);
      setProposals(p);
      const n = (t: string) => p.filter((x) => x.activity.type === t).length;
      setNotice(
        p.length
          ? { kind: "info", text: `${n("uplink")} uplink(s) and ${n("downlink")} downlink(s) proposed (hatched bars). Review them, then accept or discard.` }
          : { kind: "info", text: "No contacts needed: every activity is commanded in time and all data has a downlink." },
      );
    } catch (err) {
      setNotice({ kind: "error", text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const acceptProposals = async () => {
    if (!plan || proposals.length === 0) return;
    const items: NewActivity[] = proposals.map(({ activity: { id: _id, ...rest } }) => rest);
    const v = await mutate(() => api.addActivities(operator, plan.id, plan.version, items), `Accepted ${items.length} contact(s)`);
    if (v) setProposals([]);
  };

  const approve = () =>
    plan && mutate(() => api.approve(operator, plan.id, plan.version), "Plan approved. Command sequence frozen and ready to register.").then((v) => v && setTab("commands"));
  const register = async () => {
    if (!plan) return;
    const v = await mutate(() => api.register(operator, plan.id, plan.version));
    if (!v) return;
    setNotice(
      v.pendingRegistration
        ? {
            kind: "info",
            text: `Control system unreachable: registration queued (attempt ${v.pendingRegistration.attempts}). It is recorded and will be retried automatically; you will see it here once confirmed.`,
          }
        : { kind: "ok", text: "Command sequence registered with the satellite control system." },
    );
  };
  const revise = async () => {
    if (!plan) return;
    setBusy(true);
    try {
      const v = await api.revise(operator, plan.id);
      setPlanId(v.id);
      setTab("history");
      setNotice({ kind: "ok", text: `Created revision ${v.revision} (${v.id}) as a new draft.` });
    } catch (err) {
      setNotice({ kind: "error", text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  };
  const createPlan = async (name: string, hours: number) => {
    setBusy(true);
    try {
      const start = new Date(Math.ceil((simNowMs() + 15 * 60_000) / 60_000) * 60_000);
      const v = await api.createPlan(operator, { name, start, durationHours: hours });
      setCreating(false);
      setPlanId(v.id);
      setNotice({ kind: "ok", text: `Created ${v.id}` });
    } catch (err) {
      setNotice({ kind: "error", text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  };

  // Select an activity and scroll the timeline to it if it is off-screen.
  const focus = (a: Activity) => {
    setSelected(a.id);
    reveal(Date.parse(a.start));
  };
  const focusById = (id: string) => {
    const a = plan?.activities.find((x) => x.id === id);
    if (a) focus(a);
  };

  // --- render ------------------------------------------------------------------

  return (
    <div className="plan-ws">
      <aside className="sidebar">
        <OrderPanel
          targets={targetsQ.data ?? []}
          planned={plannedOrders(plan)}
          selectedTarget={target}
          onSelectTarget={setTarget}
          opportunities={opps}
          loadingOpps={oppsLoading}
          canAdd={actions.edit.enabled && !busy}
          addDisabledReason={actions.edit.reason}
          onHover={setHoverOpp}
          onAdd={addOpportunity}
          currentPlanId={planId}
          onOpenPlan={setPlanId}
          canCreate={!!operator.trim()}
          createDisabledReason="Sign in to add orders"
          onCreate={async (o) => {
            const created = await api.createOrder(operator, o);
            setOrderTick((t) => t + 1);
            setTarget(created.id);
            setNotice({ kind: "ok", text: `Order ${created.id} · ${created.name} created. Its imaging opportunities are listed below.` });
          }}
        />
      </aside>

      <main className="main">
        <section className="panel plan-header" aria-label="Plan">
          <div className="plan-row">
            <label className="plan-select">
              <span className="sr-only">Plan</span>
              <select value={planId ?? ""} onChange={(e) => setPlanId(e.target.value)}>
                {(plans.data ?? []).map((listed) => {
                  // The list refreshes on a timer; prefer the live copy of the open plan.
                  const p = plan?.id === listed.id ? plan : listed;
                  return (
                    <option key={p.id} value={p.id}>
                      {p.id} · {p.name} · rev {p.revision} · {p.status}
                    </option>
                  );
                })}
                {plan && !(plans.data ?? []).some((p) => p.id === plan.id) && (
                  <option value={plan.id}>
                    {plan.id} · {plan.name} · rev {plan.revision} · {plan.status}
                  </option>
                )}
              </select>
            </label>
            {plan && (
              <>
                <span className={`status-badge ${plan.status}`}>{plan.status}</span>
                {plan.pendingRegistration && (
                  <span className="status-badge queued" title={plan.pendingRegistration.lastError}>
                    registration queued · attempt {plan.pendingRegistration.attempts}
                  </span>
                )}
                <span className="hint">
                  v{plan.version} · {utcDateTime(plan.start)} → {utcDateTime(plan.end)} · edited by {plan.contributors.join(", ")}
                  {plan.approvedBy && ` · approved by ${plan.approvedBy}`}
                  {plan.registrationId && ` · ${plan.registrationId}`}
                </span>
              </>
            )}
            <span className="spacer" />
            <button type="button" className="btn" onClick={() => setCreating((c) => !c)} disabled={busy}>
              New plan
            </button>
          </div>

          {creating && <NewPlanForm onCreate={createPlan} onCancel={() => setCreating(false)} busy={busy} />}

          {plan && (
            <div className="plan-row actions">
              <span className={`chip ${plan.validation.errors ? "err" : "ok"}`}>{plan.validation.errors} errors</span>
              <span className={`chip ${plan.validation.warnings ? "warn" : "ok"}`}>{plan.validation.warnings} warnings</span>
              <span className="chip">{plan.activities.length} activities</span>
              <span className="spacer" />
              {proposals.length > 0 ? (
                <>
                  <button type="button" className="btn primary" onClick={acceptProposals} disabled={busy || !actions.edit.enabled}>
                    Accept {proposals.length} contacts
                  </button>
                  <button type="button" className="btn" onClick={() => setProposals([])} disabled={busy}>
                    Discard
                  </button>
                </>
              ) : (
                <button type="button" className="btn" onClick={propose} disabled={busy || !actions.edit.enabled} title={actions.edit.reason ?? "Book uplinks so commands reach the satellites in time, and downlinks to empty the recorders"}>
                  ⚙ Auto-schedule contacts
                </button>
              )}
              <ActionButton label="Approve" state={actions.approve} busy={busy} onClick={approve} primary />
              <ActionButton label="Register to SCS" state={actions.register} busy={busy} onClick={register} primary />
              <ActionButton label="Revise" state={actions.revise} busy={busy} onClick={revise} />
            </div>
          )}
          {plan && actions.approve.fourEyes && (
            <div className="review-callout" role="status">
              <span>
                <strong>Ready for review.</strong> You ({operator}) edited this revision, so a <strong>different operator</strong> must approve it
                (four-eyes rule). Approval unlocks <em>Register to SCS</em>.
              </span>
              <button type="button" className="btn small" onClick={() => document.getElementById("operator-input")?.focus()}>
                Switch operator
              </button>
            </div>
          )}
          {plan && !actions.approve.enabled && !actions.approve.fourEyes && plan.status === "draft" && (
            <p className="gate-hint">Approval: {actions.approve.reason}</p>
          )}
          {plan?.status === "approved" && plan.registerBy && (
            <p className={`gate-hint${actions.register.enabled ? "" : " closed"}`}>
              {actions.register.enabled
                ? `Register by ${utcDateTime(plan.registerBy)} (${formatDuration((Date.parse(plan.registerBy) - now.getTime()) / 1000)} left): the first uplink pass needs the sequence loaded.`
                : actions.register.reason}
            </p>
          )}
          {plan && <FaultBanner plan={plan} faults={faultsQ.data ?? []} onReveal={(t) => reveal(t)} nameOf={nameOf} />}
          {notice && (
            <div className={`notice ${notice.kind}`} role={notice.kind === "error" ? "alert" : "status"}>
              <span>{notice.text}</span>
              <button type="button" aria-label="Dismiss" onClick={() => setNotice(undefined)}>
                ×
              </button>
            </div>
          )}
        </section>

        {plan && view && (
          <section className="panel">
            <div className="panel-head">
              <h2>Plan timeline</h2>
              <ZoomControls spanHours={spanHours} setSpan={setSpan} pan={pan} />
              <span className="hint">
                <i className="key imaging" /> imaging <i className="key uplink" /> uplink <i className="key downlink" /> downlink <i className="key contact" /> contact <i className="key proposal" /> proposed ·
                Ctrl+wheel to zoom
              </span>
            </div>
            <PlanTimeline
              plan={plan}
              satellites={satellites}
              stations={stations}
              targets={targets}
              proposals={proposals}
              severities={severities}
              highlight={highlight}
              selectedId={selected}
              onSelect={setSelected}
              editable={actions.edit.enabled && !busy}
              onMove={move}
              now={now}
              view={view}
              onViewChange={setView}
              faults={faultsQ.data}
            />
          </section>
        )}

        {plan && (
          <div className="plan-bottom">
            <section className="panel">
              <div className="tabs" role="tablist">
                {(
                  [
                    ["issues", `Validation (${plan.validation.issues.length})`],
                    ["commands", `Commands${commands ? ` (${commands.commands.length})` : ""}`],
                    ["storage", "Storage"],
                    ["history", plan.parentId ? `History & diff` : "History"],
                  ] as [Tab, string][]
                ).map(([id, label]) => (
                  <button key={id} type="button" role="tab" aria-selected={tab === id} className={tab === id ? "on" : ""} onClick={() => setTab(id)}>
                    {label}
                  </button>
                ))}
              </div>
              <div className="tab-body">
                {tab === "issues" && <IssuesPanel issues={plan.validation.issues} onSelect={focusById} />}
                {tab === "commands" && <CommandTable seq={commands} nameOf={nameOf} highlightActivity={selected} />}
                {tab === "storage" && <StorageChart plan={plan} colorOf={colorOf} nameOf={nameOf} now={now} />}
                {tab === "history" && <HistoryPanel audit={plan.audit} diff={diff} parentId={plan.parentId} />}
              </div>
            </section>
            <section className="panel">
              <div className="panel-head">
                <h2>Inspector</h2>
              </div>
              <Inspector
                activity={selectedActivity}
                satelliteName={nameOf}
                targets={targets}
                stations={stations}
                issues={plan.validation.issues}
                commands={(commands?.commands ?? []).filter((c) => c.activityId === selected)}
                allCommands={commands?.commands}
                editable={actions.edit.enabled && !busy}
                onMove={move}
                onDelete={remove}
                faults={faultsQ.data}
              />
            </section>
          </div>
        )}
        {!plan && <p className="empty">{plans.data?.length === 0 ? "No plans yet. Create one to start planning." : "Loading plan…"}</p>}
      </main>
    </div>
  );
}

function ActionButton({ label, state, busy, onClick, primary }: { label: string; state: { enabled: boolean; reason?: string }; busy: boolean; onClick: () => void; primary?: boolean }) {
  return (
    <button type="button" className={`btn${primary ? " primary" : ""}`} disabled={busy || !state.enabled} title={state.reason} onClick={onClick}>
      {label}
    </button>
  );
}

function NewPlanForm({ onCreate, onCancel, busy }: { onCreate: (name: string, hours: number) => void; onCancel: () => void; busy: boolean }) {
  const [name, setName] = useState("Operation plan");
  const [hours, setHours] = useState(24);
  return (
    <form
      className="plan-row new-plan"
      onSubmit={(e) => {
        e.preventDefault();
        onCreate(name, hours);
      }}
    >
      <label>
        Name <input value={name} onChange={(e) => setName(e.target.value)} required />
      </label>
      <label>
        Length
        <select value={hours} onChange={(e) => setHours(Number(e.target.value))}>
          {[6, 12, 24, 48].map((h) => (
            <option key={h} value={h}>
              {h} h
            </option>
          ))}
        </select>
      </label>
      <span className="hint">starts in 15 min (commands need lead time)</span>
      <button type="submit" className="btn primary" disabled={busy}>
        Create
      </button>
      <button type="button" className="btn" onClick={onCancel}>
        Cancel
      </button>
    </form>
  );
}

/** Known faults overlapping the plan window, so planners see them before validation does. */
function FaultBanner({ plan, faults, onReveal, nameOf }: { plan: PlanView; faults: Fault[]; onReveal: (t: number) => void; nameOf: (id: number) => string }) {
  const open = relevantFaults(
    faults.filter((f) => f.status === "active" || f.status === "scheduled" || f.kind === "ephemeris_error"),
    Date.parse(plan.start),
    Date.parse(plan.end),
  );
  if (open.length === 0) return null;
  return (
    <div className="fault-banner" role="note" aria-label="Faults affecting this plan">
      <span>
        ⚠ {open.length} known fault{open.length > 1 ? "s" : ""} in this plan window:
      </span>
      {open.map((f) => (
        <button key={f.id} type="button" className={`fault-chip ${f.kind}`} onClick={() => onReveal(Date.parse(f.from))} title={f.reason}>
          {faultLabel(f)}
          {f.satelliteId ? ` · ${nameOf(f.satelliteId)}` : f.stationId ? ` · ${f.stationId}` : ""}
        </button>
      ))}
    </div>
  );
}

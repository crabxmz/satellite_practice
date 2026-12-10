import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { ApiError, api } from "../api/client";
import type { Activity, Change, CommandSequence, NewActivity, Opportunity, PlanView, Proposal } from "../api/planTypes";
import { usePolling } from "../hooks/usePolling";
import { satelliteColor, type RGB } from "../lib/colors";
import { utcDateTime } from "../lib/format";
import { Inspector } from "./Inspector";
import { OrderPanel } from "./OrderPanel";
import { CommandTable, HistoryPanel, IssuesPanel, StorageChart } from "./Panels";
import { PlanTimeline, type Highlight, type TimelineSatellite } from "./PlanTimeline";
import { planActions, plannedOrders, severityByActivity } from "./rules";

type Tab = "issues" | "commands" | "storage" | "history";
type Notice = { kind: "ok" | "error" | "info"; text: string };

const REFRESH_MS = 15_000;
const SPANS_H = [1, 3, 6, 12, 24];

interface Props {
  operator: string;
  now: Date;
}

export function PlanWorkspace({ operator, now }: Props) {
  const plans = usePolling((s) => api.plans(s), REFRESH_MS);
  const targetsQ = usePolling((s) => api.targets(s), 10 * 60_000);
  const stationsQ = usePolling((s) => api.groundStations(s), 10 * 60_000);
  const fleetQ = usePolling((s) => api.satellites(s), 60_000);

  const [planId, setPlanId] = useState<string>();
  const [plan, setPlan] = useState<PlanView>();
  const [selected, setSelected] = useState<string>();
  const [proposals, setProposals] = useState<Proposal[]>([]);
  const [tab, setTab] = useState<Tab>("issues");
  const [notice, setNotice] = useState<Notice>();
  const [busy, setBusy] = useState(false);
  const [view, setView] = useState<[Date, Date]>();
  const [target, setTarget] = useState<string>();
  const [opps, setOpps] = useState<Opportunity[]>();
  const [oppsLoading, setOppsLoading] = useState(false);
  const [hoverOpp, setHoverOpp] = useState<Opportunity>();
  const [commands, setCommands] = useState<CommandSequence>();
  const [diff, setDiff] = useState<Change[]>();
  const [creating, setCreating] = useState(false);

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
    setView(undefined);
    void load(planId, false);
    const t = setInterval(() => !busyRef.current && void load(planId, true), REFRESH_MS);
    return () => clearInterval(t);
  }, [planId, load]);

  // Default zoom: 6 h starting just before now (or at plan start).
  useEffect(() => {
    if (!plan || view) return;
    const start = Math.max(Date.parse(plan.start), Date.now() - 15 * 60_000);
    // 3 h keeps 30-second acquisitions wide enough to grab and drag.
    const s = Math.min(start, Date.parse(plan.end) - 3 * 3600_000);
    setView([new Date(s), new Date(s + 3 * 3600_000)]);
  }, [plan, view]);

  // Commands and diff follow the plan version.
  const versionKey = plan ? `${plan.id}@${plan.version}` : "";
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
    const start = new Date(Math.max(Date.parse(plan.start), Date.now()));
    const hours = Math.max(1, Math.floor((Date.parse(plan.end) - start.getTime()) / 3600_000));
    setOpps(undefined);
    setOppsLoading(true);
    api
      .opportunities(target, start, hours, ctrl.signal)
      .then(setOpps, (e: Error) => e.name !== "AbortError" && setNotice({ kind: "error", text: e.message }))
      .finally(() => setOppsLoading(false));
    return () => ctrl.abort();
  }, [plan?.id, target]); // eslint-disable-line react-hooks/exhaustive-deps

  // --- derived ---------------------------------------------------------------
  const actions = planActions(plan, operator);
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
      } else if (err instanceof ApiError && err.code === "approval_blocked") {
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
      const p = await api.proposeDownlinks(operator, plan.id);
      setProposals(p);
      setNotice(
        p.length
          ? { kind: "info", text: `${p.length} downlink(s) proposed (hatched bars). Review them, then accept or discard.` }
          : { kind: "info", text: "No downlinks needed: all recorded data already has a downlink." },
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
    const v = await mutate(() => api.addActivities(operator, plan.id, plan.version, items), `Accepted ${items.length} downlink(s)`);
    if (v) setProposals([]);
  };

  const approve = () =>
    plan && mutate(() => api.approve(operator, plan.id, plan.version), "Plan approved. Command sequence frozen and ready to register.").then((v) => v && setTab("commands"));
  const register = () =>
    plan && mutate(() => api.register(operator, plan.id, plan.version), "Command sequence registered with the satellite control system.");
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
      const start = new Date(Math.ceil((Date.now() + 15 * 60_000) / 60_000) * 60_000);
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
    setView((v) => {
      if (!v) return v;
      const s = Date.parse(a.start);
      if (s >= v[0].getTime() && s <= v[1].getTime()) return v;
      const span = v[1].getTime() - v[0].getTime();
      const start = Math.min(Math.max(s - span / 3, Date.parse(plan!.start)), Date.parse(plan!.end) - span);
      return [new Date(start), new Date(start + span)];
    });
  };
  const focusById = (id: string) => {
    const a = plan?.activities.find((x) => x.id === id);
    if (a) focus(a);
  };

  const setSpan = (hours: number) => {
    if (!plan || !view) return;
    const span = Math.min(hours * 3600_000, Date.parse(plan.end) - Date.parse(plan.start));
    const start = Math.min(Math.max(view[0].getTime(), Date.parse(plan.start)), Date.parse(plan.end) - span);
    setView([new Date(start), new Date(start + span)]);
  };
  const pan = (dir: number) => {
    if (!plan || !view) return;
    const span = view[1].getTime() - view[0].getTime();
    const start = Math.min(Math.max(view[0].getTime() + (dir * span) / 2, Date.parse(plan.start)), Date.parse(plan.end) - span);
    setView([new Date(start), new Date(start + span)]);
  };

  // --- render ------------------------------------------------------------------
  const spanH = view ? (view[1].getTime() - view[0].getTime()) / 3600_000 : 6;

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
                    Accept {proposals.length} downlinks
                  </button>
                  <button type="button" className="btn" onClick={() => setProposals([])} disabled={busy}>
                    Discard
                  </button>
                </>
              ) : (
                <button type="button" className="btn" onClick={propose} disabled={busy || !actions.edit.enabled} title={actions.edit.reason ?? "Book contacts to empty the recorders"}>
                  ⚙ Auto-schedule downlinks
                </button>
              )}
              <ActionButton label="Approve" state={actions.approve} busy={busy} onClick={approve} primary />
              <ActionButton label="Register to SCS" state={actions.register} busy={busy} onClick={register} primary />
              <ActionButton label="Revise" state={actions.revise} busy={busy} onClick={revise} />
            </div>
          )}
          {plan && !actions.approve.enabled && plan.status === "draft" && <p className="gate-hint">Approval: {actions.approve.reason}</p>}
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
              <div className="zoom" role="group" aria-label="Timeline zoom">
                <button type="button" className="btn small" onClick={() => pan(-1)} aria-label="Earlier">
                  ◀
                </button>
                {SPANS_H.map((h) => (
                  <button key={h} type="button" className={`btn small${Math.abs(spanH - h) < 0.01 ? " on" : ""}`} onClick={() => setSpan(h)}>
                    {h}h
                  </button>
                ))}
                <button type="button" className="btn small" onClick={() => pan(1)} aria-label="Later">
                  ▶
                </button>
              </div>
              <span className="hint">
                <i className="key imaging" /> imaging <i className="key downlink" /> downlink <i className="key contact" /> contact <i className="key proposal" /> proposed ·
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
                editable={actions.edit.enabled && !busy}
                onMove={move}
                onDelete={remove}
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

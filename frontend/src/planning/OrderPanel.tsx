import { useState, type FormEvent } from "react";
import type { NewOrder, Opportunity, Target } from "../api/planTypes";
import { formatDuration, utcDateTime, utcTime } from "../lib/format";

interface Props {
  targets: Target[];
  planned: Set<string>;
  selectedTarget?: string;
  onSelectTarget: (id: string) => void;
  opportunities: Opportunity[] | undefined;
  loadingOpps: boolean;
  canAdd: boolean;
  addDisabledReason?: string;
  onHover: (o: Opportunity | undefined) => void;
  onAdd: (o: Opportunity) => void;
  /** The plan on screen: its chip is highlighted. */
  currentPlanId?: string;
  /** Opens another plan from an order's plan chip. */
  onOpenPlan?: (planId: string) => void;
  /** Creates an order; absent or canCreate=false hides/disables the form. */
  onCreate?: (o: NewOrder) => Promise<void>;
  canCreate?: boolean;
  createDisabledReason?: string;
}

const STATUS_SHORT: Record<string, string> = { draft: "draft", approved: "appr", registered: "reg", superseded: "sup" };

/**
 * Customer orders on the left. Selecting one lists the windows when a
 * satellite can image it at a usable radar incidence angle, and each window
 * can be added to the plan with one click.
 */
export function OrderPanel({
  targets,
  planned,
  selectedTarget,
  onSelectTarget,
  opportunities,
  loadingOpps,
  canAdd,
  addDisabledReason,
  onHover,
  onAdd,
  currentPlanId,
  onOpenPlan,
  onCreate,
  canCreate = true,
  createDisabledReason,
}: Props) {
  const sorted = [...targets].sort((a, b) => a.priority - b.priority || a.name.localeCompare(b.name));
  const target = targets.find((t) => t.id === selectedTarget);
  const [formOpen, setFormOpen] = useState(false);
  const unplanned = targets.filter((t) => t.plans !== undefined && t.plans.length === 0).length;

  return (
    <div className="order-panel">
      <div className="order-head">
        <h2>Customer orders</h2>
        {onCreate && (
          <button
            type="button"
            className="btn small"
            aria-expanded={formOpen}
            disabled={!canCreate}
            title={canCreate ? "Add a customer order" : createDisabledReason}
            onClick={() => setFormOpen(!formOpen)}
          >
            {formOpen ? "Cancel" : "+ New order"}
          </button>
        )}
      </div>
      {formOpen && onCreate && (
        <NewOrderForm
          onCreate={async (o) => {
            await onCreate(o);
            setFormOpen(false);
          }}
        />
      )}
      {unplanned > 0 && (
        <p className="hint">
          {unplanned} order{unplanned === 1 ? " is" : "s are"} not in any plan yet.
        </p>
      )}
      <ul className="order-list" aria-label="Customer orders">
        {sorted.map((t) => (
          <li key={t.id}>
            <button
              type="button"
              className={`order${t.id === selectedTarget ? " selected" : ""}`}
              aria-pressed={t.id === selectedTarget}
              onClick={() => onSelectTarget(t.id)}
            >
              <span className={`prio p${t.priority}`}>P{t.priority}</span>
              <span className="order-main">
                <span className="order-name">{t.name}</span>
                <span className="order-meta">
                  {t.customer} · {t.mode}
                </span>
              </span>
              {planned.has(t.id) && (
                <span className="planned" title="Already has an acquisition in this plan">
                  ✓
                </span>
              )}
            </button>
            {t.plans && (
              <div className="order-plans" aria-label={`Plans imaging ${t.name}`}>
                {t.plans.length === 0 ? (
                  <span className="order-unplanned">not planned</span>
                ) : (
                  t.plans.map((p) => (
                    <button
                      key={p.planId}
                      type="button"
                      className={`plan-chip ${p.status}${p.planId === currentPlanId ? " current" : ""}`}
                      title={`${p.name} · rev ${p.revision} · ${p.status} · ${p.acquisitions} acquisition${p.acquisitions === 1 ? "" : "s"}, first ${utcDateTime(p.first)}`}
                      aria-current={p.planId === currentPlanId ? "true" : undefined}
                      onClick={() => onOpenPlan?.(p.planId)}
                    >
                      {p.planId} · {STATUS_SHORT[p.status] ?? p.status}
                      {p.acquisitions > 1 ? ` ×${p.acquisitions}` : ""}
                    </button>
                  ))
                )}
              </div>
            )}
          </li>
        ))}
      </ul>

      {target && (
        <section className="opps" aria-label={`Imaging opportunities for ${target.name}`}>
          <h2>Opportunities · {target.name}</h2>
          {loadingOpps && !opportunities && <p className="empty">Computing access windows…</p>}
          {opportunities && opportunities.length === 0 && <p className="empty">No access in the plan window at 15°–45° incidence.</p>}
          <ul className="opp-list">
            {opportunities?.map((o) => (
              <li key={`${o.satelliteId}-${o.start}`} onMouseEnter={() => onHover(o)} onMouseLeave={() => onHover(undefined)}>
                <div className="opp-main">
                  <span className="opp-sat">{o.satelliteName}</span>
                  <span className="opp-time">{utcDateTime(o.start)}</span>
                  <span className="opp-meta">
                    window {formatDuration((Date.parse(o.end) - Date.parse(o.start)) / 1000)} · incidence {o.bestIncidenceDeg.toFixed(0)}°–
                    {Math.max(o.incidenceStartDeg, o.incidenceEndDeg).toFixed(0)}°
                  </span>
                </div>
                <button
                  type="button"
                  className="btn small"
                  disabled={!canAdd}
                  title={canAdd ? `Add ${utcTime(o.suggestedStart)}–${utcTime(o.suggestedEnd)}Z acquisition` : addDisabledReason}
                  onClick={() => onAdd(o)}
                  aria-label={`Add ${o.satelliteName} acquisition at ${utcTime(o.suggestedStart)}`}
                >
                  Add
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

/** Inline form for a new customer order; the server validates and assigns the ID. */
function NewOrderForm({ onCreate }: { onCreate: (o: NewOrder) => Promise<void> }) {
  const [name, setName] = useState("");
  const [customer, setCustomer] = useState("");
  const [lat, setLat] = useState("");
  const [lon, setLon] = useState("");
  const [priority, setPriority] = useState("2");
  const [mode, setMode] = useState<NewOrder["mode"]>("stripmap");
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const la = Number(lat);
    const lo = Number(lon);
    if (!name.trim() || !customer.trim()) return setError("Name and customer are required.");
    if (lat.trim() === "" || !Number.isFinite(la) || la < -90 || la > 90) return setError("Latitude must be between -90 and 90.");
    if (lon.trim() === "" || !Number.isFinite(lo) || lo < -180 || lo > 180) return setError("Longitude must be between -180 and 180.");
    setError(undefined);
    setSaving(true);
    try {
      await onCreate({ name: name.trim(), customer: customer.trim(), lat: la, lon: lo, priority: Number(priority), mode });
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <form className="order-form" aria-label="New customer order" onSubmit={submit} noValidate>
      <label>
        Order name
        <input value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Osaka bay reclamation" maxLength={80} />
      </label>
      <label>
        Customer
        <input value={customer} onChange={(e) => setCustomer(e.target.value)} placeholder="e.g. Port authority" maxLength={80} />
      </label>
      <div className="row2">
        <label>
          Latitude °
          <input value={lat} onChange={(e) => setLat(e.target.value)} inputMode="decimal" placeholder="34.62" />
        </label>
        <label>
          Longitude °
          <input value={lon} onChange={(e) => setLon(e.target.value)} inputMode="decimal" placeholder="135.25" />
        </label>
      </div>
      <div className="row2">
        <label>
          Priority
          <select value={priority} onChange={(e) => setPriority(e.target.value)}>
            <option value="1">P1 · highest</option>
            <option value="2">P2</option>
            <option value="3">P3</option>
          </select>
        </label>
        <label>
          Imaging mode
          <select value={mode} onChange={(e) => setMode(e.target.value as NewOrder["mode"])}>
            <option value="stripmap">stripmap</option>
            <option value="spotlight">spotlight</option>
          </select>
        </label>
      </div>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      <button type="submit" className="btn primary" disabled={saving}>
        {saving ? "Creating…" : "Create order"}
      </button>
    </form>
  );
}

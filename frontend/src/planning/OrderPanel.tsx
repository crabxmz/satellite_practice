import type { Opportunity, Target } from "../api/planTypes";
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
}

/**
 * Customer orders on the left. Selecting one lists the windows when a
 * satellite can image it at a usable radar incidence angle, and each window
 * can be added to the plan with one click.
 */
export function OrderPanel({ targets, planned, selectedTarget, onSelectTarget, opportunities, loadingOpps, canAdd, addDisabledReason, onHover, onAdd }: Props) {
  const sorted = [...targets].sort((a, b) => a.priority - b.priority || a.name.localeCompare(b.name));
  const target = targets.find((t) => t.id === selectedTarget);

  return (
    <div className="order-panel">
      <h2>Customer orders</h2>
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

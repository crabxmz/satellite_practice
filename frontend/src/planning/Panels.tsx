import { useMemo } from "react";
import { scaleLinear, scaleTime } from "d3-scale";
import { utcFormat } from "d3-time-format";

import type { AuditEntry, Change, CommandSequence, Issue, PlanView } from "../api/planTypes";
import { useElementWidth } from "../hooks/usePolling";
import { rgb, type RGB } from "../lib/colors";
import { utcDateTime, utcTime } from "../lib/format";

// --- Issues --------------------------------------------------------------------

export function IssuesPanel({ issues, onSelect }: { issues: Issue[]; onSelect: (activityId: string) => void }) {
  if (issues.length === 0) {
    return <p className="ok-text big">✓ All constraints satisfied. The plan is ready for review.</p>;
  }
  return (
    <ul className="issue-list" aria-label="Validation issues">
      {issues.map((i, k) => (
        <li key={k} className={i.severity}>
          <button type="button" onClick={() => i.activityIds[0] && onSelect(i.activityIds[0])} disabled={i.activityIds.length === 0}>
            <span className="sev">{i.severity === "error" ? "✕" : "!"}</span>
            <span className="msg">{i.message}</span>
            <code className="code">{i.code}</code>
          </button>
        </li>
      ))}
    </ul>
  );
}

// --- Storage -------------------------------------------------------------------

const H = 170;
const M = { top: 12, right: 12, bottom: 22, left: 44 };
const fmtH = utcFormat("%H:%M");

/** Simulated onboard storage per satellite: imaging fills the recorder, downlinks empty it. */
export function StorageChart({ plan, colorOf, nameOf, now }: { plan: PlanView; colorOf: (id: number) => RGB; nameOf: (id: number) => string; now: Date }) {
  const [ref, width] = useElementWidth<HTMLDivElement>(600);
  const cap = plan.validation.storage[0]?.capacityMB ?? 64_000;
  const { x, y } = useMemo(
    () => ({
      x: scaleTime()
        .domain([new Date(plan.start), new Date(plan.end)])
        .range([M.left, width - M.right]),
      y: scaleLinear()
        .domain([0, cap * 1.1])
        .range([H - M.bottom, M.top]),
    }),
    [plan.start, plan.end, width, cap],
  );
  return (
    <div ref={ref} className="storage-chart">
      <svg width={width} height={H} role="img" aria-label="Onboard storage over the plan">
        {[0, 0.25, 0.5, 0.75, 1].map((f) => (
          <g key={f} transform={`translate(0,${y(cap * f)})`}>
            <line x1={M.left} x2={width - M.right} className={f === 1 ? "cap-line" : "grid"} />
            <text x={M.left - 6} y={4} textAnchor="end" className="tick">
              {Math.round((cap * f) / 1000)}
            </text>
          </g>
        ))}
        <line x1={M.left} x2={width - M.right} y1={y(cap * 0.8)} y2={y(cap * 0.8)} className="warn-line" />
        {x.ticks(Math.max(3, Math.floor(width / 110))).map((t) => (
          <text key={t.getTime()} x={x(t)} y={H - 6} textAnchor="middle" className="tick">
            {fmtH(t)}
          </text>
        ))}
        {plan.validation.storage.map((s) => (
          <path
            key={s.satelliteId}
            d={s.points.map((p, i) => `${i ? "L" : "M"}${x(new Date(p.time)).toFixed(1)},${y(p.usedMB).toFixed(1)}`).join("")}
            fill="none"
            stroke={rgb(colorOf(s.satelliteId))}
            strokeWidth={2}
          >
            <title>{nameOf(s.satelliteId)}</title>
          </path>
        ))}
        {now >= new Date(plan.start) && now <= new Date(plan.end) && <line x1={x(now)} x2={x(now)} y1={M.top} y2={H - M.bottom} className="now-line" />}
        <text x={M.left + 4} y={M.top + 8} className="axis-title">
          GB stored (capacity {Math.round(cap / 1000)} GB, warning at 80%)
        </text>
      </svg>
      <div className="legend-row">
        {plan.validation.storage.map((s) => (
          <span key={s.satelliteId}>
            <i className="swatch" style={{ background: rgb(colorOf(s.satelliteId)) }} />
            {nameOf(s.satelliteId)}
          </span>
        ))}
      </div>
    </div>
  );
}

// --- Commands ------------------------------------------------------------------

export function CommandTable({
  seq,
  nameOf,
  highlightActivity,
}: {
  seq: CommandSequence | undefined;
  nameOf: (id: number) => string;
  highlightActivity?: string;
}) {
  if (!seq) return <p className="empty">Loading command sequence…</p>;
  return (
    <div className="commands">
      <div className="cmd-head">
        <span className={`badge ${seq.preview ? "preview" : "frozen"}`}>{seq.preview ? "PREVIEW · regenerated from draft" : "FROZEN · approved sequence"}</span>
        <span className="hint">
          {seq.commands.length} commands · SHA-256 <code title={seq.checksum}>{seq.checksum.slice(0, 16)}…</code>
        </span>
      </div>
      <div className="table-scroll">
        <table className="cmd-table">
          <thead>
            <tr>
              <th>Sat</th>
              <th className="num">Seq</th>
              <th>Time (UTC)</th>
              <th>Opcode</th>
              <th>Parameters</th>
              <th>Activity</th>
              <th>Uplink</th>
            </tr>
          </thead>
          <tbody>
            {seq.commands.map((c) => (
              <tr key={`${c.satelliteId}-${c.seq}`} className={c.activityId === highlightActivity ? "hl" : undefined}>
                <td>{nameOf(c.satelliteId)}</td>
                <td className="num">{c.seq}</td>
                <td>{utcTime(c.time)}</td>
                <td>
                  <code className="opcode">{c.opcode}</code>
                </td>
                <td className="params">{c.params.map((p) => `${p.key}=${p.value}`).join("  ")}</td>
                <td>
                  <code>{c.activityId}</code>
                </td>
                <td>{c.uplinkId ? <code>{c.uplinkId}</code> : <span className="warn">none</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

// --- History -------------------------------------------------------------------

export function HistoryPanel({ audit, diff, parentId }: { audit: AuditEntry[]; diff: Change[] | undefined; parentId?: string }) {
  return (
    <div className="history">
      {parentId && (
        <section aria-label="Changes from previous revision">
          <h3>
            Changes vs {parentId} ({diff?.length ?? "…"})
          </h3>
          {diff && diff.length === 0 && <p className="empty">No changes yet.</p>}
          <ul className="diff-list">
            {diff?.map((c) => (
              <li key={c.activityId} className={c.kind}>
                <span className="kind">{c.kind === "added" ? "+" : c.kind === "removed" ? "−" : "~"}</span>
                <code>{c.activityId}</code> {(c.after ?? c.before)!.type}{" "}
                {c.kind === "modified" && c.before && c.after ? (
                  <span>
                    {c.fields?.join(", ")}: {utcTime(c.before.start)}–{utcTime(c.before.end)} → <strong>{utcTime(c.after.start)}–{utcTime(c.after.end)}</strong>
                  </span>
                ) : (
                  <span>
                    {utcDateTime((c.after ?? c.before)!.start)}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
      <section aria-label="Audit log">
        <h3>Audit log</h3>
        <table className="audit-table">
          <tbody>
            {[...audit].reverse().map((e, i) => (
              <tr key={i}>
                <td className="nowrap">{utcDateTime(e.time)}</td>
                <td className="nowrap">v{e.version}</td>
                <td className="nowrap">
                  <strong>{e.actor}</strong>
                </td>
                <td className="nowrap">{e.action.replace(/_/g, " ")}</td>
                <td className="detail">{e.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </div>
  );
}

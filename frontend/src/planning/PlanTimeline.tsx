import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { scaleTime } from "d3-scale";
import { utcFormat } from "d3-time-format";

import type { Activity, ActivityState, Fault, PlanView, Proposal, Severity, Target } from "../api/planTypes";
import { FAULT_SCOPE, faultLabel, faultOverlaps, faultWindow } from "../lib/faults";
import type { GroundStation } from "../api/types";
import { useElementWidth } from "../hooks/usePolling";
import { rgb, type RGB } from "../lib/colors";
import { formatDuration, utcTime } from "../lib/format";
import { shiftActivity } from "./rules";

export interface TimelineSatellite {
  id: number;
  name: string;
  color: RGB;
}

export interface Highlight {
  satelliteId: number;
  start: string;
  end: string;
}

interface Props {
  plan: PlanView;
  satellites: TimelineSatellite[];
  stations: Map<string, GroundStation>;
  targets: Map<string, Target>;
  proposals: Proposal[];
  severities: Map<string, Severity>;
  highlight?: Highlight;
  selectedId?: string;
  onSelect: (id: string | undefined) => void;
  editable: boolean;
  onMove: (a: Activity, start: Date, end: Date) => void;
  now: Date;
  view: [Date, Date];
  onViewChange: (v: [Date, Date]) => void;
  /** Execution states from telemetry; when present, bars show what actually happened. */
  states?: Record<string, ActivityState>;
  /** Known faults, drawn on the rows and contacts they affect. */
  faults?: Fault[];
}

const LABEL_W = 110;
const ROW_H = 54;
const AXIS_H = 24;
const CONTACT_Y = 6;
const CONTACT_H = 9;
const ACT_Y = 20;
const ACT_H = 26;
const DRAG_THRESHOLD_PX = 3;
const MIN_SPAN_MS = 10 * 60_000;
const NUDGE_MS = 10_000;

export const ACTIVITY_COLORS = { imaging: "#f59e0b", downlink: "#38bdf8", uplink: "#a78bfa" } as const;
const fmtTick = utcFormat("%H:%M");
const STATE_GLYPH: Partial<Record<ActivityState, string>> = { degraded: "◐", completed: "✓", failed: "✕", missed: "⊘", cancelled: "–", in_progress: "▶", on_board: "●" };

interface Drag {
  id: string;
  startX: number;
  deltaMs: number;
  moved: boolean;
}

/**
 * The editable contact and activity plan. Each row is a satellite with two
 * lanes: ground contacts on top (when a downlink is possible) and planned
 * activities below. Draft activities can be dragged or nudged with the
 * arrow keys. Validation problems are drawn directly on the bars, so the
 * operator sees what is wrong where it is wrong.
 */
export function PlanTimeline(props: Props) {
  const { plan, satellites, stations, targets, proposals, severities, highlight, selectedId, onSelect, editable, onMove, now, view, onViewChange, states, faults = [] } =
    props;
  const canEdit = (a: Activity) => editable && !a.locked;
  const [ref, width] = useElementWidth<HTMLDivElement>(900);
  const svgRef = useRef<SVGSVGElement>(null);
  const [drag, setDrag] = useState<Drag>();

  const planStart = Date.parse(plan.start);
  const planEnd = Date.parse(plan.end);
  const x = useMemo(() => scaleTime().domain(view).range([LABEL_W, Math.max(LABEL_W + 200, width - 8)]).clamp(false), [view, width]);
  const height = AXIS_H + satellites.length * ROW_H + 4;
  const rowOf = new Map(satellites.map((s, i) => [s.id, i]));

  // Wheel to zoom around the cursor. Registered manually because React's
  // onWheel is passive and cannot preventDefault page scrolling.
  const viewRef = useRef(view);
  viewRef.current = view;
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey && !e.altKey) return; // plain wheel scrolls the page
      e.preventDefault();
      const [v0, v1] = viewRef.current.map((d) => d.getTime()) as [number, number];
      const rect = el.getBoundingClientRect();
      const frac = Math.min(1, Math.max(0, (e.clientX - rect.left - LABEL_W) / (rect.width - LABEL_W - 8)));
      const pivot = v0 + frac * (v1 - v0);
      const span = Math.min(planEnd - planStart, Math.max(MIN_SPAN_MS, (v1 - v0) * (e.deltaY > 0 ? 1.25 : 0.8)));
      onViewChange(clampView(pivot - frac * span, span, planStart, planEnd));
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [onViewChange, planStart, planEnd]);

  const ticks = x.ticks(Math.max(3, Math.floor(width / 110)));
  const visible = (s: string, e: string) => Date.parse(e) >= view[0].getTime() && Date.parse(s) <= view[1].getTime();

  const onPointerDown = (e: PointerEvent<SVGRectElement>, a: Activity) => {
    if (!canEdit(a)) return;
    e.currentTarget.setPointerCapture?.(e.pointerId);
    setDrag({ id: a.id, startX: e.clientX, deltaMs: 0, moved: false });
  };
  const onPointerMove = (e: PointerEvent<SVGRectElement>) => {
    if (!drag) return;
    const dx = e.clientX - drag.startX;
    const deltaMs = x.invert(LABEL_W + dx).getTime() - x.invert(LABEL_W).getTime();
    setDrag({ ...drag, deltaMs, moved: drag.moved || Math.abs(dx) >= DRAG_THRESHOLD_PX });
  };
  const onPointerUp = (a: Activity) => {
    if (drag?.id === a.id && drag.moved && Math.abs(drag.deltaMs) >= 1000) {
      const { start, end } = shiftActivity(a, drag.deltaMs);
      onMove(a, start, end);
    }
    onSelect(a.id);
    setDrag(undefined);
  };
  const onKeyDown = (e: KeyboardEvent<SVGRectElement>, a: Activity) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      onSelect(a.id);
    } else if (canEdit(a) && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
      e.preventDefault();
      const { start, end } = shiftActivity(a, (e.key === "ArrowLeft" ? -1 : 1) * NUDGE_MS * (e.shiftKey ? 6 : 1));
      onMove(a, start, end);
    }
  };

  const label = (a: Activity) => {
    if (a.type === "imaging") return targets.get(a.targetId ?? "")?.name ?? a.targetId ?? "imaging";
    const st = stations.get(a.stationId ?? "")?.name ?? a.stationId ?? "";
    return `${a.type === "uplink" ? "↑" : "↓"} ${st}`;
  };

  return (
    <div ref={ref} className="plan-timeline">
      <Overview plan={plan} width={width} view={view} onViewChange={onViewChange} satellites={satellites} now={now} faults={faults} />
      <svg
        ref={svgRef}
        width={width}
        height={height}
        role="application"
        aria-label="Plan timeline. Select an activity and use arrow keys to move it by 10 seconds."
        onClick={(e) => e.target === e.currentTarget && onSelect(undefined)}
      >
        <defs>
          <clipPath id="plot-clip">
            <rect x={LABEL_W} y={0} width={Math.max(0, width - LABEL_W - 8)} height={height} />
          </clipPath>
          <pattern id="proposal-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <rect width="6" height="6" fill="rgba(56,189,248,0.12)" />
            <line x1="0" y1="0" x2="0" y2="6" stroke="rgba(56,189,248,0.6)" strokeWidth="2" />
          </pattern>
          <pattern id="proposal-hatch-uplink" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <rect width="6" height="6" fill="rgba(167,139,250,0.14)" />
            <line x1="0" y1="0" x2="0" y2="6" stroke="rgba(167,139,250,0.75)" strokeWidth="2" />
          </pattern>
        </defs>

        {ticks.map((t) => (
          <g key={t.getTime()} transform={`translate(${x(t)},0)`}>
            <line y1={AXIS_H - 4} y2={height} className="grid" />
            <text y={AXIS_H - 9} textAnchor="middle" className="tick">
              {fmtTick(t)}
            </text>
          </g>
        ))}

        {satellites.map((s, i) => (
          <g key={s.id} transform={`translate(0,${AXIS_H + i * ROW_H})`}>
            <rect width={width} height={ROW_H} className={i % 2 ? "row odd" : "row"} />
            <rect x={0} y={8} width={3} height={ROW_H - 16} fill={rgb(s.color)} />
            <text x={10} y={ROW_H / 2 + 4} className="row-label">
              {s.name}
            </text>
          </g>
        ))}

        <g clipPath="url(#plot-clip)">
          {/* outside the plan window */}
          <rect x={x(new Date(planEnd))} y={AXIS_H} width={Math.max(0, width)} height={height} className="out-of-plan" />
          <rect x={0} y={AXIS_H} width={Math.max(0, x(new Date(planStart)))} height={height} className="out-of-plan" />

          {highlight && rowOf.has(highlight.satelliteId) && (
            <rect
              data-testid="opportunity-highlight"
              x={x(new Date(highlight.start))}
              y={AXIS_H + rowOf.get(highlight.satelliteId)! * ROW_H + 2}
              width={Math.max(3, x(new Date(highlight.end)) - x(new Date(highlight.start)))}
              height={ROW_H - 4}
              className="opp-highlight"
            />
          )}

          {/* system-wide faults: shade the whole plot */}
          {faults
            .filter((f) => FAULT_SCOPE[f.kind] === "system" && faultOverlaps(f, view[0].getTime(), view[1].getTime()))
            .map((f) => {
              const x0 = Math.max(LABEL_W, x(new Date(f.from)));
              const x1 = f.end ? x(new Date(f.end)) : width;
              return (
                <g key={f.id} data-testid="fault-band" data-kind={f.kind}>
                  <rect x={x0} y={AXIS_H} width={Math.max(3, x1 - x0)} height={height - AXIS_H} className={`fault-band ${f.kind}`}>
                    <title>{`${faultLabel(f)} · ${f.reason ?? ""}`}</title>
                  </rect>
                  <text x={x0 + 4} y={AXIS_H + 10} className="fault-label">
                    {faultLabel(f)}
                  </text>
                </g>
              );
            })}
          {/* satellite faults: band over that satellite's row */}
          {faults
            .filter((f) => FAULT_SCOPE[f.kind] === "satellite" && f.satelliteId && rowOf.has(f.satelliteId) && faultOverlaps(f, view[0].getTime() - 1, view[1].getTime()))
            .map((f) => {
              const row = rowOf.get(f.satelliteId!)!;
              const x0 = Math.max(LABEL_W, x(new Date(f.from)));
              const instant = f.kind === "ephemeris_error";
              const x1 = instant ? x0 + 2 : f.end ? x(new Date(f.end)) : width;
              const y = AXIS_H + row * ROW_H + 1;
              return (
                <g key={f.id} data-testid="fault-band" data-kind={f.kind}>
                  <rect x={x0} y={y} width={Math.max(2, x1 - x0)} height={ROW_H - 2} className={`fault-band ${f.kind}`}>
                    <title>{`${faultLabel(f)} · ${f.reason ?? ""}`}</title>
                  </rect>
                  <text x={x0 + 4} y={y + ROW_H - 6} className="fault-label">
                    {faultLabel(f)}
                  </text>
                </g>
              );
            })}
          {plan.contacts
            .filter((c) => rowOf.has(c.satelliteId) && visible(c.aos, c.los))
            .map((c) => {
              const x0 = x(new Date(c.aos));
              const w = Math.max(2, x(new Date(c.los)) - x0);
              const hit = faults.find(
                (f) => FAULT_SCOPE[f.kind] === "station" && f.stationId === c.stationId && faultOverlaps(f, Date.parse(c.aos), Date.parse(c.los)),
              );
              return (
                <g key={`${c.satelliteId}-${c.stationId}-${c.aos}`} data-testid="contact-bar" data-fault={hit?.kind}>
                  <rect
                    x={x0}
                    y={AXIS_H + rowOf.get(c.satelliteId)! * ROW_H + CONTACT_Y}
                    width={w}
                    height={CONTACT_H}
                    rx={2}
                    className={`contact-bar${hit ? ` fault ${hit.kind}` : ""}`}
                  >
                    <title>{`${c.stationName} contact\n${utcTime(c.aos)}–${utcTime(c.los)}Z · max el ${c.maxElevationDeg.toFixed(0)}°${hit ? `\n⚠ ${faultLabel(hit)}${hit.reason ? ` (${hit.reason})` : ""}` : ""}`}</title>
                  </rect>
                  {w > 34 && (
                    <text x={x0 + 3} y={AXIS_H + rowOf.get(c.satelliteId)! * ROW_H + CONTACT_Y + 7.5} className="contact-label">
                      {c.stationId.toUpperCase()}
                    </text>
                  )}
                </g>
              );
            })}

          {proposals
            .filter((p) => rowOf.has(p.activity.satelliteId))
            .map((p) => {
              const a = p.activity;
              const x0 = x(new Date(a.start));
              return (
                <rect
                  key={a.id}
                  data-testid="proposal-bar"
                  x={x0}
                  y={AXIS_H + rowOf.get(a.satelliteId)! * ROW_H + ACT_Y}
                  width={Math.max(8, x(new Date(a.end)) - x0)}
                  height={ACT_H}
                  rx={3}
                  fill={a.type === "uplink" ? "url(#proposal-hatch-uplink)" : "url(#proposal-hatch)"}
                  className={`proposal-bar ${a.type}`}
                >
                  <title>{`Proposed ${a.type} · ${p.reason}`}</title>
                </rect>
              );
            })}

          {plan.activities
            .filter((a) => rowOf.has(a.satelliteId))
            .map((a) => {
              const shifted = drag?.id === a.id && drag.moved ? shiftActivity(a, drag.deltaMs) : undefined;
              const s = shifted?.start ?? new Date(a.start);
              const e = shifted?.end ?? new Date(a.end);
              const x0 = x(s);
              const w = Math.max(8, x(e) - x0);
              const y = AXIS_H + rowOf.get(a.satelliteId)! * ROW_H + ACT_Y;
              const sev = severities.get(a.id);
              const selected = a.id === selectedId;
              const state = states?.[a.id];
              const cls = [
                "activity-bar",
                a.type,
                sev ? `sev-${sev}` : "",
                selected ? "selected" : "",
                canEdit(a) ? "editable" : "",
                a.locked ? "locked" : "",
                state ? `st-${state}` : "",
                shifted ? "dragging" : "",
              ]
                .filter(Boolean)
                .join(" ");
              return (
                <g key={a.id}>
                  <rect
                    data-testid="activity-bar"
                    data-id={a.id}
                    data-severity={sev ?? "ok"}
                    data-state={state}
                    x={x0}
                    y={y}
                    width={w}
                    height={ACT_H}
                    rx={3}
                    fill={ACTIVITY_COLORS[a.type]}
                    className={cls}
                    tabIndex={0}
                    role="button"
                    aria-pressed={selected}
                    aria-label={`${a.type} ${label(a)} at ${utcTime(a.start)}Z${state ? `, ${state.replace("_", " ")}` : ""}${a.locked ? ", locked" : ""}${sev ? `, has ${sev}` : ""}`}
                    onPointerDown={(ev) => onPointerDown(ev, a)}
                    onPointerMove={onPointerMove}
                    onPointerUp={() => onPointerUp(a)}
                    onKeyDown={(ev) => onKeyDown(ev, a)}
                  >
                    <title>{`${a.type} · ${label(a)}${state ? ` · ${state.replace("_", " ")}` : ""}${a.locked ? " · locked (committed on board)" : ""}\n${utcTime(a.start)}–${utcTime(a.end)}Z (${formatDuration((Date.parse(a.end) - Date.parse(a.start)) / 1000)})`}</title>
                  </rect>
                  {w > 54 && !shifted && (
                    <text x={x0 + 5} y={y + ACT_H / 2 + 4} className="activity-label" pointerEvents="none">
                      {label(a)}
                    </text>
                  )}
                  {state && STATE_GLYPH[state] && !shifted && (
                    <text x={x0 + w / 2} y={y - 3} textAnchor="middle" className={`state-glyph ${state}`} pointerEvents="none">
                      {STATE_GLYPH[state]}
                    </text>
                  )}
                  {shifted && (
                    <text x={x0} y={y - 3} className="drag-label" pointerEvents="none">
                      {`${utcTime(s)}Z (${drag!.deltaMs >= 0 ? "+" : "−"}${formatDuration(Math.abs(drag!.deltaMs) / 1000)})`}
                    </text>
                  )}
                </g>
              );
            })}

          {now.getTime() >= view[0].getTime() && now.getTime() <= view[1].getTime() && (
            <line x1={x(now)} x2={x(now)} y1={AXIS_H - 4} y2={height} className="now-line" pointerEvents="none" />
          )}
        </g>
      </svg>
    </div>
  );
}

function clampView(start: number, span: number, min: number, max: number): [Date, Date] {
  const s = Math.min(Math.max(start, min), Math.max(min, max - span));
  return [new Date(s), new Date(s + span)];
}

/** Whole-plan minimap: shows where the activities are and which part is zoomed in. Click to jump. */
function Overview({
  plan,
  width,
  view,
  onViewChange,
  satellites,
  now,
  faults,
}: {
  faults: Fault[];
  plan: PlanView;
  width: number;
  view: [Date, Date];
  onViewChange: (v: [Date, Date]) => void;
  satellites: TimelineSatellite[];
  now: Date;
}) {
  const start = Date.parse(plan.start);
  const end = Date.parse(plan.end);
  const x = scaleTime().domain([new Date(start), new Date(end)]).range([LABEL_W, Math.max(LABEL_W + 200, width - 8)]);
  const color = new Map(satellites.map((s) => [s.id, s.color]));
  const span = view[1].getTime() - view[0].getTime();
  return (
    <svg
      width={width}
      height={24}
      className="overview"
      aria-label="Plan overview; click to jump"
      onClick={(e) => {
        const rect = e.currentTarget.getBoundingClientRect();
        const t = x.invert(e.clientX - rect.left).getTime();
        onViewChange(clampView(t - span / 2, span, start, end));
      }}
    >
      <rect x={LABEL_W} y={4} width={Math.max(0, x.range()[1]! - LABEL_W)} height={16} className="overview-bg" />
      {plan.activities.map((a) => (
        <rect key={a.id} x={x(new Date(a.start))} y={a.type === "imaging" ? 6 : 13} width={2} height={5} fill={rgb(color.get(a.satelliteId) ?? [200, 200, 200])} />
      ))}
      {/* faults across the whole plan, so ones outside the view are not missed */}
      {faults
        .filter((f) => f.kind !== "ephemeris_error" && faultOverlaps(f, start, end))
        .map((f) => {
          const x0 = x(new Date(Math.max(start, Date.parse(f.from))));
          const x1 = x(new Date(Math.min(end, f.end ? Date.parse(f.end) : end)));
          return (
            <rect key={f.id} data-testid="overview-fault" data-kind={f.kind} x={x0} y={19} width={Math.max(3, x1 - x0)} height={4} className={`overview-fault ${f.kind}`}>
              <title>{`${faultLabel(f)}${f.satelliteId ? "" : f.stationId ? ` · ${f.stationId}` : ""} · ${faultWindow(f)}`}</title>
            </rect>
          );
        })}
      <rect x={x(view[0])} y={2} width={Math.max(3, x(view[1]) - x(view[0]))} height={20} className="overview-window" />
      {now.getTime() >= start && now.getTime() <= end && <line x1={x(now)} x2={x(now)} y1={2} y2={22} className="now-line" />}
      <text x={8} y={16} className="tick">
        overview
      </text>
    </svg>
  );
}

import { useMemo } from "react";
import { scaleTime } from "d3-scale";
import { utcFormat } from "d3-time-format";

import type { GroundStation, Pass } from "../api/types";
import { rgb, type RGB } from "../lib/colors";
import { formatDuration, utcTime } from "../lib/format";
import { useElementWidth } from "../hooks/usePolling";

interface Props {
  stations: GroundStation[];
  passes: Pass[];
  colorOf: (noradId: number) => RGB;
  start: Date;
  end: Date;
  now: Date;
  selectedId: number | undefined;
  onSelect: (noradId: number) => void;
}

const ROW_H = 28;
const LABEL_W = 120;
const AXIS_H = 34;
const fmtHour = utcFormat("%H:%M");

/**
 * Gantt-style contact plan: one row per ground station, one bar per pass.
 * Operators use this view to spot gaps in coverage and contacts that
 * compete for the same antenna.
 */
export function PassTimeline({ stations, passes, colorOf, start, end, now, selectedId, onSelect }: Props) {
  const [ref, width] = useElementWidth<HTMLDivElement>();
  const height = AXIS_H + stations.length * ROW_H + 4;

  const x = useMemo(
    () => scaleTime().domain([start, end]).range([LABEL_W, Math.max(LABEL_W + 100, width - 8)]),
    [start, end, width],
  );
  const ticks = x.ticks(Math.max(2, Math.floor(width / 90)));
  const rowOf = new Map(stations.map((s, i) => [s.id, i]));

  return (
    <div ref={ref} className="timeline">
      <svg width={width} height={height} role="img" aria-label="Contact plan timeline">
        {ticks.map((t) => (
          <g key={t.getTime()} transform={`translate(${x(t)},0)`}>
            <line y1={AXIS_H - 4} y2={height} className="grid" />
            <text y={AXIS_H - 8} textAnchor="middle" className="tick">
              {fmtHour(t)}
            </text>
          </g>
        ))}

        {stations.map((s, i) => (
          <g key={s.id} transform={`translate(0,${AXIS_H + i * ROW_H})`}>
            <rect x={0} width={width} height={ROW_H} className={i % 2 ? "row odd" : "row"} />
            <text x={8} y={ROW_H / 2 + 4} className="row-label">
              {s.name}
            </text>
          </g>
        ))}

        {passes.map((p) => {
          const row = rowOf.get(p.stationId);
          if (row === undefined) return null;
          const x0 = Math.max(LABEL_W, x(new Date(p.aos)));
          const x1 = Math.min(x.range()[1]!, x(new Date(p.los)));
          if (x1 <= x0) return null;
          const faded = selectedId !== undefined && p.satelliteId !== selectedId;
          const label = `${p.satelliteName} → ${p.stationName}\nAOS ${utcTime(p.aos)}Z · LOS ${utcTime(p.los)}Z\n${formatDuration(p.durationSeconds)} · max el ${p.maxElevationDeg.toFixed(1)}°`;
          return (
            <rect
              key={`${p.satelliteId}-${p.stationId}-${p.aos}`}
              data-testid="pass-bar"
              x={x0}
              y={AXIS_H + row * ROW_H + 5}
              width={Math.max(2, x1 - x0)}
              height={ROW_H - 10}
              rx={3}
              fill={rgb(colorOf(p.satelliteId), faded ? 0.25 : 0.9)}
              className="pass-bar"
              onClick={() => onSelect(p.satelliteId)}
            >
              <title>{label}</title>
            </rect>
          );
        })}

        {now >= start && now <= end && (
          <g transform={`translate(${x(now)},0)`}>
            <line y1={AXIS_H - 4} y2={height} className="now-line" />
            <text y={10} textAnchor="middle" className="now-label">
              now
            </text>
          </g>
        )}
      </svg>
    </div>
  );
}

import { useMemo } from "react";
import { scaleLinear, scaleTime } from "d3-scale";
import { utcFormat } from "d3-time-format";

import type { Position } from "../api/types";
import { rgb, type RGB } from "../lib/colors";
import { useElementWidth } from "../hooks/usePolling";

interface Props {
  points: Position[];
  color: RGB;
  now: Date;
}

const H = 150;
const M = { top: 10, right: 12, bottom: 22, left: 44 };
const fmt = utcFormat("%H:%M");

/**
 * Altitude over the track window. Over one orbit, a near-circular orbit
 * still varies by ~20 km because of eccentricity and Earth's oblateness,
 * which this chart makes visible.
 */
export function AltitudeChart({ points, color, now }: Props) {
  const [ref, width] = useElementWidth<HTMLDivElement>(400);

  const { x, y, d } = useMemo(() => {
    const times = points.map((p) => new Date(p.time));
    const alts = points.map((p) => p.altKm);
    const lo = Math.min(...alts);
    const hi = Math.max(...alts);
    const pad = Math.max(2, (hi - lo) * 0.15);
    const x = scaleTime()
      .domain([times[0] ?? now, times[times.length - 1] ?? now])
      .range([M.left, width - M.right]);
    const y = scaleLinear()
      .domain([lo - pad, hi + pad])
      .nice()
      .range([H - M.bottom, M.top]);
    const d = points.map((p, i) => `${i ? "L" : "M"}${x(times[i]!).toFixed(1)},${y(p.altKm).toFixed(1)}`).join("");
    return { x, y, d };
  }, [points, width, now]);

  const nowX = x(now);
  return (
    <div ref={ref} className="altitude-chart">
      {points.length < 2 ? (
        <p className="empty">Select a satellite to see its altitude profile.</p>
      ) : (
      <svg width={width} height={H} role="img" aria-label="Altitude profile">
        {y.ticks(4).map((t) => (
          <g key={t} transform={`translate(0,${y(t)})`}>
            <line x1={M.left} x2={width - M.right} className="grid" />
            <text x={M.left - 6} y={4} textAnchor="end" className="tick">
              {t}
            </text>
          </g>
        ))}
        {x.ticks(Math.max(2, Math.floor(width / 100))).map((t) => (
          <text key={t.getTime()} x={x(t)} y={H - 6} textAnchor="middle" className="tick">
            {fmt(t)}
          </text>
        ))}
        <path d={d} fill="none" stroke={rgb(color)} strokeWidth={2} />
        {nowX >= M.left && nowX <= width - M.right && <line x1={nowX} x2={nowX} y1={M.top} y2={H - M.bottom} className="now-line" />}
        <text x={M.left + 4} y={M.top + 10} className="axis-title">
          km
        </text>
      </svg>
      )}
    </div>
  );
}

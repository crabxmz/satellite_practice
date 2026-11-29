import type { Pass } from "../api/types";
import { rgb, type RGB } from "../lib/colors";
import { countdown, formatDuration, utcDateTime } from "../lib/format";

interface Props {
  passes: Pass[];
  colorOf: (noradId: number) => RGB;
  now: Date;
  limit?: number;
}

/** Upcoming contacts, soonest first. Passes in progress stay at the top. */
export function PassTable({ passes, colorOf, now, limit = 12 }: Props) {
  const upcoming = passes.filter((p) => new Date(p.los) > now).slice(0, limit);

  if (upcoming.length === 0) {
    return <p className="empty">No upcoming contacts in the planning window.</p>;
  }

  return (
    <table className="pass-table">
      <thead>
        <tr>
          <th>Satellite</th>
          <th>Station</th>
          <th>AOS (UTC)</th>
          <th>Status</th>
          <th className="num">Duration</th>
          <th className="num">Max el</th>
        </tr>
      </thead>
      <tbody>
        {upcoming.map((p) => {
          const status = countdown(now, p.aos, p.los);
          return (
            <tr key={`${p.satelliteId}-${p.stationId}-${p.aos}`} className={status === "in progress" ? "live" : undefined}>
              <td>
                <i className="swatch" style={{ background: rgb(colorOf(p.satelliteId)) }} />
                {p.satelliteName}
              </td>
              <td>{p.stationName}</td>
              <td>{utcDateTime(p.aos)}</td>
              <td>{status}</td>
              <td className="num">{formatDuration(p.durationSeconds)}</td>
              <td className="num">{p.maxElevationDeg.toFixed(1)}°</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

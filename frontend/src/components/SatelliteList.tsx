import type { Pass, Satellite } from "../api/types";
import { rgb, type RGB } from "../lib/colors";
import { countdown, formatLat, formatLon } from "../lib/format";

/** Defaults; the backend's /limits are the source of truth. */
export const TLE_WARN_HOURS = 24;
export const STALE_TLE_HOURS = 72;

interface Props {
  satellites: { sat: Satellite; color: RGB }[];
  passes: Pass[];
  selectedId: number | undefined;
  onSelect: (noradId: number) => void;
  now: Date;
  /** Older than this: amber "aging" (predictions degrading). */
  warnHours?: number;
  /** Older than this: red "stale" (geometry checks unreliable). */
  staleHours?: number;
}

export function SatelliteList({ satellites, passes, selectedId, onSelect, now, warnHours = TLE_WARN_HOURS, staleHours = STALE_TLE_HOURS }: Props) {
  return (
    <ul className="sat-list" aria-label="Satellites">
      {satellites.map(({ sat, color }) => {
        const next = passes.find((p) => p.satelliteId === sat.noradId && new Date(p.los) > now);
        const stale = sat.tleAgeHours > staleHours;
        const aging = !stale && sat.tleAgeHours > warnHours;
        const selected = sat.noradId === selectedId;
        return (
          <li key={sat.noradId}>
            <button
              type="button"
              className={`sat-card${selected ? " selected" : ""}`}
              aria-pressed={selected}
              onClick={() => onSelect(sat.noradId)}
              style={{ borderLeftColor: rgb(color) }}
            >
              <div className="sat-card-head">
                <span className="sat-name">{sat.name}</span>
                <span className="sat-id">#{sat.noradId}</span>
              </div>
              <dl className="sat-metrics">
                <div>
                  <dt>Lat / Lon</dt>
                  <dd>
                    {formatLat(sat.position.lat)} {formatLon(sat.position.lon)}
                  </dd>
                </div>
                <div>
                  <dt>Altitude</dt>
                  <dd>{sat.position.altKm.toFixed(1)} km</dd>
                </div>
                <div>
                  <dt>Next contact</dt>
                  <dd>{next ? `${next.stationName} ${countdown(now, next.aos, next.los)}` : "none in window"}</dd>
                </div>
                <div>
                  <dt>TLE age</dt>
                  <dd
                    className={stale ? "bad" : aging ? "warn" : undefined}
                    title={stale ? `Older than ${staleHours} h: geometry checks unreliable, refresh before planning` : aging ? `Older than ${warnHours} h: timing errors growing` : undefined}
                  >
                    {sat.tleAgeHours.toFixed(1)} h{stale ? " ⚠ stale" : aging ? " ⚠ aging" : ""}
                  </dd>
                </div>
              </dl>
            </button>
          </li>
        );
      })}
    </ul>
  );
}

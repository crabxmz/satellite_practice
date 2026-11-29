import type { GroundStation, Pass, Satellite } from "../api/types";

export const NOW = new Date("2026-11-29T12:00:00Z");

export function makeSatellite(overrides: Partial<Satellite> = {}): Satellite {
  return {
    noradId: 99001,
    name: "SAR-DEMO-1",
    epoch: "2026-11-29T00:00:00Z",
    tleAgeHours: 12,
    inclinationDeg: 97.6,
    periodMinutes: 95.9,
    tle: { line1: "1 99001U ...", line2: "2 99001 ..." },
    position: { time: NOW.toISOString(), lat: 35.5, lon: 139.2, altKm: 562.3, speedKmS: 7.58 },
    ...overrides,
  };
}

export const STATIONS: GroundStation[] = [
  { id: "tky", name: "Tokyo", lat: 35.68, lon: 139.77, altKm: 0, minElevationDeg: 5 },
  { id: "svb", name: "Svalbard", lat: 78.23, lon: 15.39, altKm: 0.5, minElevationDeg: 5 },
];

export function makePass(overrides: Partial<Pass> = {}): Pass {
  return {
    satelliteId: 99001,
    satelliteName: "SAR-DEMO-1",
    stationId: "tky",
    stationName: "Tokyo",
    aos: "2026-11-29T12:10:00Z",
    tca: "2026-11-29T12:15:00Z",
    los: "2026-11-29T12:20:00Z",
    durationSeconds: 600,
    maxElevationDeg: 42.5,
    ...overrides,
  };
}

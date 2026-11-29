export const EARTH_RADIUS_KM = 6378.137;

export type LonLat = [lon: number, lat: number];

/**
 * Splits a ground track wherever it crosses the ±180° meridian.
 *
 * On a flat map, a line from lon 179° to lon -179° would otherwise be drawn
 * across the whole world. At each crossing we interpolate the latitude where
 * the track meets the edge, end the current segment at +180 (or -180), and
 * start the next one from the opposite edge.
 */
export function splitAntimeridian(points: LonLat[]): LonLat[][] {
  const segments: LonLat[][] = [];
  let current: LonLat[] = [];

  points.forEach((p, i) => {
    if (i === 0) {
      current.push(p);
      return;
    }
    const prev = points[i - 1]!;
    const dLon = p[0] - prev[0];
    if (Math.abs(dLon) > 180) {
      // Crossing: eastward if the longitude jumps from + to -.
      const east = dLon < 0;
      const edge = east ? 180 : -180;
      const unwrapped = east ? p[0] + 360 : p[0] - 360;
      const t = (edge - prev[0]) / (unwrapped - prev[0]);
      const lat = prev[1] + t * (p[1] - prev[1]);
      current.push([edge, lat]);
      segments.push(current);
      current = [[-edge, lat], p];
    } else {
      current.push(p);
    }
  });
  if (current.length > 0) segments.push(current);
  return segments.filter((s) => s.length > 1);
}

/**
 * Radius (km, along the ground) of the area from which a satellite at
 * `altKm` is visible above `minElevationDeg`. It uses the Earth central
 * angle λ = acos(Re/(Re+h) · cos ε) − ε, on a spherical Earth.
 */
export function visibilityRadiusKm(altKm: number, minElevationDeg: number): number {
  const e = (minElevationDeg * Math.PI) / 180;
  const lambda = Math.acos((EARTH_RADIUS_KM / (EARTH_RADIUS_KM + altKm)) * Math.cos(e)) - e;
  return lambda * EARTH_RADIUS_KM;
}

/** Graticule lines every `step` degrees, already split for a flat map. */
export function graticule(step = 30): LonLat[][] {
  const lines: LonLat[][] = [];
  for (let lon = -180; lon <= 180; lon += step) {
    const line: LonLat[] = [];
    for (let lat = -85; lat <= 85; lat += 5) line.push([lon, lat]);
    lines.push(line);
  }
  for (let lat = -60; lat <= 60; lat += step) {
    const line: LonLat[] = [];
    for (let lon = -180; lon <= 180; lon += 5) line.push([lon, lat]);
    lines.push(line);
  }
  return lines;
}

/** Sub-solar point, used to shade the night side of the map. */
export function subsolarPoint(date: Date): LonLat {
  const ms = date.getTime();
  const d = ms / 86_400_000 + 2440587.5 - 2451545.0; // days since J2000
  const g = ((357.529 + 0.98560028 * d) * Math.PI) / 180;
  const q = 280.459 + 0.98564736 * d;
  const L = ((q + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g)) * Math.PI) / 180;
  const eps = ((23.439 - 0.00000036 * d) * Math.PI) / 180;
  const decl = Math.asin(Math.sin(eps) * Math.sin(L));
  const ra = Math.atan2(Math.cos(eps) * Math.sin(L), Math.cos(L));
  const gmst = ((18.697374558 + 24.06570982441908 * d) % 24) * 15;
  let lon = (ra * 180) / Math.PI - gmst;
  lon = ((((lon + 180) % 360) + 360) % 360) - 180;
  return [lon, (decl * 180) / Math.PI];
}

/** Polygon covering the night hemisphere (approximate day/night terminator). */
export function nightPolygon(date: Date): LonLat[] {
  const [sunLon, sunLat] = subsolarPoint(date);
  const decl = (sunLat * Math.PI) / 180;
  // Avoid division by zero at the equinoxes.
  const tanDecl = Math.tan(Math.abs(decl) < 1e-4 ? 1e-4 : decl);
  const ring: LonLat[] = [];
  for (let lon = -180; lon <= 180; lon += 2) {
    const ha = ((lon - sunLon) * Math.PI) / 180;
    const lat = (Math.atan(-Math.cos(ha) / tanDecl) * 180) / Math.PI;
    ring.push([lon, lat]);
  }
  // Close the polygon over the pole that is in darkness.
  const darkPole = sunLat > 0 ? -85 : 85;
  ring.push([180, darkPole], [-180, darkPole]);
  return ring;
}

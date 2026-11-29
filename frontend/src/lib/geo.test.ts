import { describe, expect, it } from "vitest";
import { nightPolygon, splitAntimeridian, subsolarPoint, visibilityRadiusKm, type LonLat } from "./geo";

describe("splitAntimeridian", () => {
  it("leaves a track that does not cross ±180° intact", () => {
    const pts: LonLat[] = [[10, 0], [20, 5], [30, 10]];
    expect(splitAntimeridian(pts)).toEqual([pts]);
  });

  it("splits an eastward crossing and interpolates the edge latitude", () => {
    const segs = splitAntimeridian([[170, 0], [178, 4], [-178, 8], [-170, 12]]);
    expect(segs).toHaveLength(2);
    expect(segs[0]!.at(-1)).toEqual([180, 6]);
    expect(segs[1]![0]).toEqual([-180, 6]);
    expect(segs[1]!.at(-1)).toEqual([-170, 12]);
  });

  it("splits a westward crossing", () => {
    const segs = splitAntimeridian([[-175, 10], [175, 20]]);
    expect(segs).toHaveLength(2);
    expect(segs[0]!.at(-1)![0]).toBe(-180);
    expect(segs[1]![0]![0]).toBe(180);
    expect(segs[0]!.at(-1)![1]).toBeCloseTo(15);
  });

  it("drops degenerate single-point segments", () => {
    expect(splitAntimeridian([[1, 1]])).toEqual([]);
  });
});

describe("visibilityRadiusKm", () => {
  it("matches the textbook value for a 560 km orbit and 5° mask", () => {
    // λ = acos(Re/(Re+h)·cos5°) − 5° ≈ 18.6° → ≈ 2,070 km
    expect(visibilityRadiusKm(560, 5)).toBeGreaterThan(2000);
    expect(visibilityRadiusKm(560, 5)).toBeLessThan(2150);
  });

  it("shrinks as the elevation mask rises and grows with altitude", () => {
    expect(visibilityRadiusKm(560, 20)).toBeLessThan(visibilityRadiusKm(560, 5));
    expect(visibilityRadiusKm(800, 5)).toBeGreaterThan(visibilityRadiusKm(560, 5));
  });
});

describe("sun position", () => {
  it("puts the sub-solar point near the Tropic of Capricorn at the December solstice", () => {
    const [, lat] = subsolarPoint(new Date("2026-12-21T12:00:00Z"));
    expect(lat).toBeCloseTo(-23.4, 0);
  });

  it("puts the sub-solar point near the Greenwich meridian at 12:00 UTC", () => {
    const [lon] = subsolarPoint(new Date("2026-03-20T12:00:00Z"));
    expect(Math.abs(lon)).toBeLessThan(3); // equation of time is a few degrees at most
  });

  it("closes the night polygon over the dark pole", () => {
    const ring = nightPolygon(new Date("2026-12-21T12:00:00Z"));
    expect(ring.at(-1)![1]).toBe(85); // northern winter: north pole is dark
  });
});

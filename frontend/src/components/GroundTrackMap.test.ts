import { describe, expect, it } from "vitest";
import { clampView, fitZoom } from "./GroundTrackMap";

describe("clampView", () => {
  it("leaves a valid camera where the user put it (pan/zoom must not drift)", () => {
    const v = { longitude: 31.4, latitude: 7.8, zoom: 2 };
    const out = clampView(v, 1090, 518);
    expect(out.latitude).toBeCloseTo(7.8, 6);
    expect(out.longitude).toBeCloseTo(31.4, 6);
    expect(clampView(out, 1090, 518)).toEqual(out); // stable when applied repeatedly
  });

  it("keeps the camera inside one world and finite", () => {
    const out = clampView({ longitude: 500, latitude: 120, zoom: Number.NaN }, 1090, 518);
    expect(out.zoom).toBeCloseTo(fitZoom(1090));
    expect(out.longitude).toBe(0);
    expect(Number.isFinite(out.latitude) && Math.abs(out.latitude) < 85.06).toBe(true);
  });
});

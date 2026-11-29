import { describe, expect, it } from "vitest";
import { countdown, formatDuration, formatLat, formatLon, utcDateTime, utcTime } from "./format";

describe("format", () => {
  it("formats durations at the right granularity", () => {
    expect(formatDuration(45)).toBe("45s");
    expect(formatDuration(570)).toBe("9m 30s");
    expect(formatDuration(3720)).toBe("1h 02m");
    expect(formatDuration(-5)).toBe("0s");
  });

  it("formats UTC times regardless of the local time zone", () => {
    expect(utcTime("2026-11-29T03:04:05Z")).toBe("03:04:05");
    expect(utcDateTime("2026-11-29T03:04:05Z")).toBe("Nov 29 03:04Z");
  });

  it("describes a pass relative to now", () => {
    const now = new Date("2026-11-29T12:00:00Z");
    expect(countdown(now, "2026-11-29T12:10:00Z", "2026-11-29T12:20:00Z")).toBe("T-10m 00s");
    expect(countdown(now, "2026-11-29T11:55:00Z", "2026-11-29T12:05:00Z")).toBe("in progress");
    expect(countdown(now, "2026-11-29T11:00:00Z", "2026-11-29T11:10:00Z")).toBe("ended");
  });

  it("formats hemispheres", () => {
    expect(formatLat(-12.345)).toBe("12.35°S");
    expect(formatLon(139.7)).toBe("139.70°E");
  });
});

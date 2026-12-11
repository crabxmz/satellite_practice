import { afterEach, describe, expect, it, vi } from "vitest";
import { clockSpeed, setClock, simNow, syncClock } from "./clock";

describe("simulation clock", () => {
  afterEach(() => {
    vi.useRealTimers();
    setClock(new Date().toISOString(), 1);
  });

  it("extrapolates server time at the server's speed", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2030-01-01T00:00:00Z")); // the browser clock is wrong on purpose
    setClock("2026-12-11T09:00:00Z", 60);
    vi.advanceTimersByTime(60_000); // one real minute
    expect(simNow().toISOString()).toBe("2026-12-11T10:00:00.000Z");
    expect(clockSpeed()).toBe(60);
  });

  it("keeps the previous sync when the server is unreachable", async () => {
    setClock("2026-12-11T09:00:00Z", 1);
    const before = simNow().getTime();
    await syncClock(() => Promise.reject(new Error("offline")));
    expect(Math.abs(simNow().getTime() - before)).toBeLessThan(1000);
  });
});

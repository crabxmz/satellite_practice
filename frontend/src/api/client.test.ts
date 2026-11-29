import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, api, buildUrl } from "./client";

afterEach(() => vi.unstubAllGlobals());

describe("buildUrl", () => {
  it("drops empty parameters", () => {
    expect(buildUrl("/passes", { duration: "24h", satellite: undefined, station: "" })).toBe("/api/v1/passes?duration=24h");
  });
});

describe("api", () => {
  it("sends RFC 3339 times without milliseconds", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ passes: [] }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    await api.passes({ start: new Date("2026-11-29T12:00:00.123Z"), durationHours: 6, satellite: 99001 });

    const url = fetchMock.mock.calls[0]![0] as string;
    expect(url).toContain("start=2026-11-29T12%3A00%3A00Z");
    expect(url).toContain("duration=6h");
    expect(url).toContain("satellite=99001");
  });

  it("turns the backend error body into an ApiError", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ error: { code: "not_found", message: "satellite 1: not found" } }), { status: 404 }),
      ),
    );
    await expect(api.satellites()).rejects.toMatchObject({ status: 404, code: "not_found", message: "satellite 1: not found" });
  });

  it("reports network failures clearly", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    const err = await api.satellites().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe("network");
  });
});

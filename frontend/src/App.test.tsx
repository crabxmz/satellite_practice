import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import App, { splitTrack } from "./App";
import { STATIONS, makePass, makeSatellite } from "./test/fixtures";

// WebGL is not available in jsdom, so replace the map with a stub.
vi.mock("./components/GroundTrackMap", () => ({
  GroundTrackMap: ({ satellites }: { satellites: unknown[] }) => <div data-testid="map">{satellites.length} satellites on map</div>,
}));

function respond(url: string) {
  const json = (v: unknown) => Promise.resolve(new Response(JSON.stringify(v), { status: 200 }));
  if (url.includes("/groundtrack")) return json({ noradId: 99001, start: "", stepSeconds: 30, points: [] });
  if (url.startsWith("/api/v1/satellites"))
    return json([makeSatellite(), makeSatellite({ noradId: 99002, name: "SAR-DEMO-2" })]);
  if (url.startsWith("/api/v1/groundstations")) return json(STATIONS);
  if (url.startsWith("/api/v1/passes"))
    return json({ start: new Date(Date.now() - 3600_000).toISOString(), end: new Date(Date.now() + 12 * 3600_000).toISOString(), passes: [makePass({ aos: new Date(Date.now() + 600_000).toISOString(), los: new Date(Date.now() + 1200_000).toISOString() })] });
  return Promise.resolve(new Response("{}", { status: 404 }));
}

describe("App", () => {
  beforeEach(() => vi.stubGlobal("fetch", vi.fn((url: string) => respond(url))));
  afterEach(() => vi.unstubAllGlobals());

  it("loads the fleet, selects the first satellite and shows the contact plan", async () => {
    render(<App />);
    expect(await screen.findByText("2 satellites on map")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /SAR-DEMO-1/ })).toHaveAttribute("aria-pressed", "true"));
    expect(screen.getByRole("status")).toHaveTextContent(/Live/);
    expect(await screen.findAllByTestId("pass-bar")).toHaveLength(1);
    expect(screen.getByLabelText("Two-line element set")).toHaveTextContent("1 99001U");
  });

  it("switches the selected satellite", async () => {
    render(<App />);
    await userEvent.click(await screen.findByRole("button", { name: /SAR-DEMO-2/ }));
    expect(screen.getByRole("button", { name: /SAR-DEMO-2/ })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText("Upcoming contacts · SAR-DEMO-2")).toBeInTheDocument();
  });

  it("shows an error state when the API is down", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    render(<App />);
    expect(await screen.findByText(/API error: Cannot reach the API server/)).toBeInTheDocument();
  });
});

describe("splitTrack", () => {
  it("splits at the cut time and joins past and future without a gap", () => {
    const t = (m: number) => new Date(Date.UTC(2026, 10, 29, 12, m)).toISOString();
    const track = {
      noradId: 1,
      start: t(0),
      stepSeconds: 60,
      points: [0, 1, 2, 3].map((m) => ({ time: t(m), lat: m, lon: m * 10, altKm: 560 })),
    };
    const { past, future } = splitTrack(track, Date.parse(t(1)));
    expect(past).toEqual([[[0, 0], [10, 1]]]);
    expect(future).toEqual([[[10, 1], [20, 2], [30, 3]]]);
  });
});

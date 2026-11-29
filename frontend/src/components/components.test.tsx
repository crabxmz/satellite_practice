import { describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { SatelliteList } from "./SatelliteList";
import { PassTimeline } from "./PassTimeline";
import { PassTable } from "./PassTable";
import { NOW, STATIONS, makePass, makeSatellite } from "../test/fixtures";
import { satelliteColor } from "../lib/colors";

const colorOf = () => satelliteColor(0);

describe("SatelliteList", () => {
  const sats = [
    { sat: makeSatellite(), color: satelliteColor(0) },
    { sat: makeSatellite({ noradId: 99002, name: "SAR-DEMO-2", tleAgeHours: 100 }), color: satelliteColor(1) },
  ];

  it("shows position, next contact and selection state", () => {
    render(<SatelliteList satellites={sats} passes={[makePass()]} selectedId={99001} onSelect={() => {}} now={NOW} />);
    const first = screen.getByRole("button", { name: /SAR-DEMO-1/ });
    expect(first).toHaveAttribute("aria-pressed", "true");
    expect(within(first).getByText("35.50°N 139.20°E")).toBeInTheDocument();
    expect(within(first).getByText("Tokyo T-10m 00s")).toBeInTheDocument();
    expect(within(screen.getByRole("button", { name: /SAR-DEMO-2/ })).getByText("none in window")).toBeInTheDocument();
  });

  it("warns about stale TLEs", () => {
    render(<SatelliteList satellites={sats} passes={[]} selectedId={undefined} onSelect={() => {}} now={NOW} />);
    expect(screen.getByText(/100\.0 h ⚠ stale/)).toBeInTheDocument();
  });

  it("selects a satellite on click", async () => {
    const onSelect = vi.fn();
    render(<SatelliteList satellites={sats} passes={[]} selectedId={99001} onSelect={onSelect} now={NOW} />);
    await userEvent.click(screen.getByRole("button", { name: /SAR-DEMO-2/ }));
    expect(onSelect).toHaveBeenCalledWith(99002);
  });
});

describe("PassTimeline", () => {
  const start = new Date("2026-11-29T11:00:00Z");
  const end = new Date("2026-11-29T23:00:00Z");

  it("draws one bar per pass in the window, with details in a tooltip", () => {
    const passes = [
      makePass(),
      makePass({ stationId: "svb", stationName: "Svalbard", aos: "2026-11-29T13:00:00Z", los: "2026-11-29T13:08:00Z" }),
      makePass({ stationId: "mars", stationName: "Mars" }), // unknown station is ignored
      makePass({ aos: "2026-11-30T05:00:00Z", los: "2026-11-30T05:10:00Z" }), // outside the window
    ];
    render(
      <PassTimeline stations={STATIONS} passes={passes} colorOf={colorOf} start={start} end={end} now={NOW} selectedId={undefined} onSelect={() => {}} />,
    );
    const bars = screen.getAllByTestId("pass-bar");
    expect(bars).toHaveLength(2);
    expect(bars[0]!.querySelector("title")!.textContent).toContain("AOS 12:10:00Z");
    expect(screen.getByText("now")).toBeInTheDocument();
    expect(screen.getByText("Tokyo")).toBeInTheDocument();
  });

  it("places bars in time order from left to right", () => {
    const passes = [makePass({ aos: "2026-11-29T20:00:00Z", los: "2026-11-29T20:10:00Z" }), makePass()];
    render(<PassTimeline stations={STATIONS} passes={passes} colorOf={colorOf} start={start} end={end} now={NOW} selectedId={undefined} onSelect={() => {}} />);
    const [late, early] = screen.getAllByTestId("pass-bar").map((b) => Number(b.getAttribute("x")));
    expect(early!).toBeLessThan(late!);
  });

  it("selects the satellite when a bar is clicked", async () => {
    const onSelect = vi.fn();
    render(<PassTimeline stations={STATIONS} passes={[makePass({ satelliteId: 42 })]} colorOf={colorOf} start={start} end={end} now={NOW} selectedId={undefined} onSelect={onSelect} />);
    await userEvent.click(screen.getByTestId("pass-bar"));
    expect(onSelect).toHaveBeenCalledWith(42);
  });
});

describe("PassTable", () => {
  it("lists only passes that have not ended and marks live ones", () => {
    const passes = [
      makePass({ aos: "2026-11-29T11:00:00Z", los: "2026-11-29T11:08:00Z" }), // ended
      makePass({ aos: "2026-11-29T11:58:00Z", los: "2026-11-29T12:05:00Z" }), // live
      makePass(),
    ];
    render(<PassTable passes={passes} colorOf={colorOf} now={NOW} />);
    const rows = screen.getAllByRole("row").slice(1);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveClass("live");
    expect(within(rows[0]!).getByText("in progress")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("T-10m 00s")).toBeInTheDocument();
    expect(within(rows[1]!).getByText("42.5°")).toBeInTheDocument();
  });

  it("shows an empty state", () => {
    render(<PassTable passes={[]} colorOf={colorOf} now={NOW} />);
    expect(screen.getByText(/No upcoming contacts/)).toBeInTheDocument();
  });
});

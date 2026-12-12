import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { OperationsView } from "./OperationsView";
import type { Execution, PlanSummary } from "../api/planTypes";
import { makeActivity, makePlan, TARGETS } from "../test/planFixtures";
import { STATIONS, makeSatellite } from "../test/fixtures";

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });

const plan = makePlan({
  status: "registered",
  registrationId: "SCS-20261210-0001",
  registeredBy: "bob",
  activities: [
    makeActivity({ id: "U-1", type: "uplink", targetId: undefined, stationId: "svb", start: "2026-12-10T09:30:00Z", end: "2026-12-10T09:32:00Z" }),
    makeActivity(),
    makeActivity({ id: "A-2", type: "downlink", targetId: undefined, stationId: "svb", start: "2026-12-10T10:20:00Z", end: "2026-12-10T10:26:00Z" }),
  ],
});
const summary: PlanSummary = { ...plan };

const execution: Execution = {
  planId: plan.id,
  status: "registered",
  asOf: "2026-12-10T10:05:00Z",
  states: { "U-1": "completed", "A-1": "failed", "A-2": "on_board" },
  summary: { completed: 1, failed: 1, on_board: 1 },
  attention: [
    {
      severity: "error",
      code: "safe_mode",
      message: "Spacecraft safe mode · SAR-DEMO-1 since 10:00Z (battery undervoltage).",
      activityIds: ["A-2"],
      action: "resolve_fault",
      faultId: "FLT-001",
      runbook: ["Page the spacecraft engineer.", "Mark resolved when NOMINAL."],
    },
    {
      severity: "error",
      code: "imaging_failed",
      message: "Acquisition of Tokyo Bay port on SAR-DEMO-1 failed: SAR_ACQ_START reported \"payload fault\".",
      activityIds: ["A-1"],
      action: "revise",
    },
  ],
  batches: [{ uplinkId: "U-1", satelliteId: 99001, stationId: "svb", start: "2026-12-10T09:30:00Z", end: "2026-12-10T09:32:00Z", commands: 12, state: "on_board" }],
  commands: [],
  events: [
    { time: "2026-12-10T10:00:00Z", registrationId: "SCS-1", satelliteId: 99001, activityId: "A-1", kind: "command_failed", severity: "error", message: "SAR_ACQ_START failed: payload fault" },
    { time: "2026-12-10T09:32:00Z", registrationId: "SCS-1", satelliteId: 99001, activityId: "U-1", kind: "uplink_ack", message: "Uplink via svb acknowledged: 12 commands loaded and verified" },
  ],
};

const FAULTS = [
  { id: "FLT-001", kind: "safe_mode", satelliteId: 99001, from: "2026-12-10T10:00:00Z", reason: "battery undervoltage", status: "active", createdBy: "ops" },
];
const CATALOG = [
  { kind: "station_outage", title: "Ground station outage", category: "Ground segment", scope: "station", severity: "error", detection: "d", effect: "Uplinks and downlinks fail.", runbook: ["a", "b"] },
  { kind: "safe_mode", title: "Spacecraft safe mode", category: "Spacecraft", scope: "satellite", severity: "error", detection: "d", effect: "The on-board timeline is flushed.", runbook: ["a", "b"] },
];
const CRAFT = [{ satelliteId: 99001, mode: "SAFE", storageMB: 6000, capacityMB: 64000, clockOffsetSec: 0, payloadOk: true, commandsOnBoard: 110, commandSlots: 120, asOf: "2026-12-10T10:05:00Z", stale: false }];
const ALERTS = [
  { id: 7, time: "2026-12-10T10:01:00Z", planId: "PLN-0001", severity: "error", code: "safe_mode", message: "Safe mode on SAR-DEMO-1", activityIds: [] },
  { id: 8, time: "2026-12-10T10:02:00Z", planId: "PLN-0003", severity: "error", code: "station_outage", message: "Svalbard outage hits the afternoon plan", activityIds: [] },
];

function fakeApi() {
  const calls: { method: string; url: string; operator?: string; body?: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const path = url.split("?")[0]!;
      calls.push({ method, url, operator: (init.headers as Record<string, string> | undefined)?.["X-Operator"], body: init.body as string | undefined });
      const routes: Record<string, () => Response> = {
        "GET /api/v1/plans": () => json([summary]),
        [`GET /api/v1/plans/${plan.id}`]: () => json(plan),
        [`GET /api/v1/plans/${plan.id}/execution`]: () => json(execution),
        [`POST /api/v1/plans/${plan.id}/revisions`]: () => json({ ...plan, id: "PLN-0009", status: "draft", parentId: plan.id }, 201),
        "GET /api/v1/satellites": () => json([makeSatellite()]),
        "GET /api/v1/groundstations": () => json(STATIONS),
        "GET /api/v1/targets": () => json(TARGETS),
        "GET /api/v1/faults": () => json(FAULTS),
        "GET /api/v1/faults/catalog": () => json(CATALOG),
        "POST /api/v1/faults": () => json({ ...FAULTS[0], id: "FLT-009" }, 201),
        "POST /api/v1/faults/FLT-001/resolve": () => json({ ...FAULTS[0], status: "resolved", resolvedBy: "ops" }),
        "GET /api/v1/spacecraft": () => json(CRAFT),
        "GET /api/v1/alerts": () => json(ALERTS),
        "POST /api/v1/alerts/7/ack": () => json({ ...ALERTS[0], ackedBy: "ops" }),
      };
      return routes[`${method} ${path}`]?.() ?? json({ error: { code: "not_found", message: path } }, 404);
    }),
  );
  return calls;
}

describe("OperationsView", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("puts problems first and creates a recovery revision in one click", async () => {
    const calls = fakeApi();
    const onOpenPlan = vi.fn();
    render(<OperationsView operator="carol" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={onOpenPlan} />);

    const attention = await screen.findByRole("region", { name: "Needs attention" });
    expect(await within(attention).findByText(/payload fault/)).toBeInTheDocument();
    await userEvent.click(within(attention).getByRole("button", { name: "Create recovery revision" }));

    const post = calls.find((c) => c.method === "POST" && c.url.endsWith("/revisions"))!;
    expect(post.operator).toBe("carol");
    expect(onOpenPlan).toHaveBeenCalledWith("PLN-0009");
  });

  it("names affected activities readably and keeps other plans' alerts out of this plan's view", async () => {
    fakeApi();
    render(<OperationsView operator="ops" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    expect(await within(attention).findByRole("button", { name: "ACQ Tokyo Bay port 10:00" })).toBeInTheDocument();
    expect(within(attention).getByRole("button", { name: "DL svb 10:20" })).toBeInTheDocument();

    const alerts = await screen.findByRole("region", { name: "Alerts" });
    expect(await within(alerts).findByText("Safe mode on SAR-DEMO-1")).toBeInTheDocument();
    expect(within(alerts).queryByText(/afternoon plan/)).not.toBeInTheDocument();
    await userEvent.click(within(alerts).getByRole("button", { name: "+ 1 unacknowledged on other plans" }));
    expect(within(alerts).getByText(/afternoon plan/)).toBeInTheDocument();
  });

  it("shows execution state on the timeline, uplink batches and telemetry", async () => {
    fakeApi();
    render(<OperationsView operator="carol" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    await screen.findByText("1 failed");
    const bars = await screen.findAllByTestId("activity-bar");
    expect(bars.find((b) => b.dataset.id === "A-1")).toHaveAttribute("data-state", "failed");
    expect(bars.find((b) => b.dataset.id === "U-1")).toHaveAttribute("data-state", "completed");
    expect(within(screen.getByRole("table", { name: "Uplink batches" })).getByText("on board")).toBeInTheDocument();

    const log = screen.getByRole("table", { name: "Event log" });
    expect(within(log).getAllByRole("row")).toHaveLength(2);
    await userEvent.click(screen.getByLabelText(/problems only/));
    expect(within(screen.getByRole("table", { name: "Event log" })).getAllByRole("row")).toHaveLength(1);
  });

  it("injects a fault from the catalog as the signed-in operator", async () => {
    const calls = fakeApi();
    render(<OperationsView operator="ops" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    const panel = await screen.findByRole("region", { name: "Faults" });
    await userEvent.selectOptions(within(panel).getByLabelText("Fault type"), "safe_mode");
    expect(within(panel).getByText(/timeline is flushed/)).toBeInTheDocument(); // effect shown before injecting
    await userEvent.click(within(panel).getByRole("button", { name: "Inject fault" }));
    const post = calls.find((c) => c.method === "POST" && c.url.endsWith("/faults"))!;
    expect(post.operator).toBe("ops");
    expect(JSON.parse(post.body!)).toMatchObject({ kind: "safe_mode", satelliteId: 99001, durationMinutes: 120 });
  });

  it("shows the runbook on fault attention items and resolves the fault", async () => {
    const calls = fakeApi();
    render(<OperationsView operator="ops" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    expect(await within(attention).findByText(/Runbook \(2 steps\)/)).toBeInTheDocument();
    await userEvent.click(within(attention).getByRole("button", { name: "Mark fault resolved" }));
    expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/faults/FLT-001/resolve"))).toBe(true);
  });

  it("shows spacecraft telemetry, fault marks on the timeline and alerts", async () => {
    const calls = fakeApi();
    render(<OperationsView operator="ops" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    const strip = await screen.findByLabelText("Spacecraft telemetry");
    expect(await within(strip).findByText("SAFE")).toBeInTheDocument();
    // 110 of 120 command slots in use is flagged before the table fills.
    expect(within(strip).getByText("CMD 110/120")).toHaveClass("warn");
    expect((await screen.findAllByTestId("fault-band")).some((b) => b.dataset.kind === "safe_mode")).toBe(true);
    const alerts = await screen.findByRole("region", { name: "Alerts" });
    await userEvent.click(within(alerts).getByRole("button", { name: "Acknowledge" }));
    expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/alerts/7/ack"))).toBe(true);
  });
});

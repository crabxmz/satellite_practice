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

function fakeApi() {
  const calls: { method: string; url: string; operator?: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const path = url.split("?")[0]!;
      calls.push({ method, url, operator: (init.headers as Record<string, string> | undefined)?.["X-Operator"] });
      const routes: Record<string, () => Response> = {
        "GET /api/v1/plans": () => json([summary]),
        [`GET /api/v1/plans/${plan.id}`]: () => json(plan),
        [`GET /api/v1/plans/${plan.id}/execution`]: () => json(execution),
        [`POST /api/v1/plans/${plan.id}/revisions`]: () => json({ ...plan, id: "PLN-0009", status: "draft", parentId: plan.id }, 201),
        "GET /api/v1/satellites": () => json([makeSatellite()]),
        "GET /api/v1/groundstations": () => json(STATIONS),
        "GET /api/v1/targets": () => json(TARGETS),
        "GET /api/v1/outages": () => json([{ id: "OUT-1", stationId: "svb", from: "2026-12-10T11:00:00Z", to: "2026-12-10T13:00:00Z", reason: "snow" }]),
        "POST /api/v1/outages": () => json({ id: "OUT-2" }, 201),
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

  it("declares a station outage as the current operator", async () => {
    const calls = fakeApi();
    render(<OperationsView operator="ops" now={new Date("2026-12-10T10:05:00Z")} onOpenPlan={() => {}} />);
    await screen.findByText(/snow/);
    await userEvent.click(await screen.findByRole("button", { name: "Declare outage" }));
    const post = calls.find((c) => c.method === "POST" && c.url.endsWith("/outages"))!;
    expect(post.operator).toBe("ops");
  });
});

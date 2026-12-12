import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { PlanWorkspace } from "./PlanWorkspace";
import { makePlan, TARGETS } from "../test/planFixtures";
import { STATIONS, makeSatellite } from "../test/fixtures";
import type { PlanView } from "../api/planTypes";

type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });

/** Minimal fake backend that routes on method + path. */
function fakeApi(plan: PlanView, overrides: Record<string, Handler> = {}) {
  const calls: { method: string; url: string; body?: unknown; operator?: string }[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const path = url.split("?")[0]!;
    const headers = (init.headers ?? {}) as Record<string, string>;
    calls.push({ method, url, body: init.body ? JSON.parse(String(init.body)) : undefined, operator: headers["X-Operator"] });
    const key = `${method} ${path}`;
    if (overrides[key]) return overrides[key]!(url, init);
    if (key === "GET /api/v1/plans") return json([plan]);
    if (key === `GET /api/v1/plans/${plan.id}`) return json(plan);
    if (key === `GET /api/v1/plans/${plan.id}/commands`) return json({ checksum: "c".repeat(64), preview: true, commands: [] });
    if (key === "GET /api/v1/targets") return json(TARGETS);
    if (key === "GET /api/v1/groundstations") return json(STATIONS);
    if (key === "GET /api/v1/satellites") return json([makeSatellite()]);
    return json({ error: { code: "not_found", message: key } }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  return calls;
}

const clean = () => makePlan({ validation: { errors: 0, warnings: 0, issues: [], storage: [] } });

describe("PlanWorkspace", () => {
  beforeEach(() => vi.useRealTimers());
  afterEach(() => vi.unstubAllGlobals());

  it("explains why the author cannot approve their own plan", async () => {
    fakeApi(clean());
    render(<PlanWorkspace operator="alice" now={new Date("2026-12-10T08:00:00Z")} />);
    const approve = await screen.findByRole("button", { name: "Approve" });
    expect(approve).toBeDisabled();
    expect(screen.getByText(/four-eyes rule/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Switch operator" })).toBeInTheDocument();
  });

  it("approves as a second operator, sending the version it reviewed", async () => {
    const plan = clean();
    const calls = fakeApi(plan, {
      [`POST /api/v1/plans/${plan.id}/approve`]: () => json({ ...plan, status: "approved", version: plan.version + 1, approvedBy: "bob" }),
    });
    render(<PlanWorkspace operator="bob" now={new Date("2026-12-10T08:00:00Z")} />);
    await userEvent.click(await screen.findByRole("button", { name: "Approve" }));
    expect(await screen.findByText(/Plan approved/)).toBeInTheDocument();
    const post = calls.find((c) => c.method === "POST")!;
    expect(post.operator).toBe("bob");
    expect(post.body).toEqual({ version: plan.version });
    expect(screen.getByRole("button", { name: "Register to SCS" })).toBeEnabled();
  });

  it("reloads and tells the operator when someone else changed the plan first", async () => {
    const plan = clean();
    let current = plan;
    fakeApi(plan, {
      [`GET /api/v1/plans/${plan.id}`]: () => json(current),
      [`POST /api/v1/plans/${plan.id}/approve`]: () => {
        current = { ...plan, version: plan.version + 1, updatedBy: "carol" };
        return json({ error: { code: "version_conflict", message: "plan was modified by someone else" } }, 409);
      },
    });
    render(<PlanWorkspace operator="bob" now={new Date("2026-12-10T08:00:00Z")} />);
    await userEvent.click(await screen.findByRole("button", { name: "Approve" }));
    expect(await screen.findByText(/Someone else changed this plan first/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText(new RegExp(`v${plan.version + 1}`))).toBeInTheDocument());
  });

  it("shows proposed contacts for review and accepts them in one versioned edit", async () => {
    const plan = makePlan();
    const proposal = { activity: { id: "tmp", type: "downlink", satelliteId: 99001, stationId: "svb", start: "2026-12-10T10:30:30Z", end: "2026-12-10T10:32:00Z" }, reason: "drains 6.0 GB" };
    const calls = fakeApi(plan, {
      [`POST /api/v1/plans/${plan.id}/proposals/contacts`]: () => json([proposal]),
      [`POST /api/v1/plans/${plan.id}/activities`]: () => json({ ...plan, version: plan.version + 1 }),
    });
    render(<PlanWorkspace operator="alice" now={new Date("2026-12-10T08:00:00Z")} />);
    await userEvent.click(await screen.findByRole("button", { name: /Auto-schedule contacts/ }));
    expect(await screen.findByText(/0 uplink\(s\) and 1 downlink\(s\) proposed/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Accept 1 contacts" }));
    await screen.findByText(/Accepted 1 contact/);
    const add = calls.find((c) => c.method === "POST" && c.url.endsWith("/activities"))!;
    expect(add.body).toEqual({ version: plan.version, activities: [{ type: "downlink", satelliteId: 99001, stationId: "svb", start: proposal.activity.start, end: proposal.activity.end }] });
  });

  it("lists validation issues with the error count", async () => {
    fakeApi(makePlan());
    render(<PlanWorkspace operator="alice" now={new Date("2026-12-10T08:00:00Z")} />);
    expect(await screen.findByText("1 errors")).toBeInTheDocument();
    expect(screen.getByText(/not visible from Svalbard/)).toBeInTheDocument();
  });
});

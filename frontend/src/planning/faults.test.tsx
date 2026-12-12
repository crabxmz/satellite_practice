import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { PlanTimeline } from "./PlanTimeline";
import { Inspector } from "./Inspector";
import { planActions } from "./rules";
import { PlanWorkspace } from "./PlanWorkspace";
import { OperatorControl } from "../components/OperatorControl";
import type { SessionState } from "../hooks/useSession";
import { api } from "../api/client";
import { setToken } from "../lib/session";
import { satelliteColor } from "../lib/colors";
import { makeActivity, makePlan } from "../test/planFixtures";
import { STATIONS, makeSatellite } from "../test/fixtures";
import type { Fault, PlanView } from "../api/planTypes";

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });
const view: [Date, Date] = [new Date("2026-12-10T09:30:00Z"), new Date("2026-12-10T11:30:00Z")];

const SAFE: Fault = { id: "FLT-1", kind: "safe_mode", satelliteId: 99001, from: "2026-12-10T10:10:00Z", status: "active", reason: "battery" };
const OUTAGE: Fault = { id: "FLT-2", kind: "station_outage", stationId: "svb", from: "2026-12-10T10:00:00Z", end: "2026-12-10T12:00:00Z", status: "active" };

afterEach(() => {
  vi.unstubAllGlobals();
  setToken(undefined);
});

describe("fault marks on the plan timeline", () => {
  it("draws satellite faults as row bands and flags contacts at a faulty station", () => {
    render(
      <PlanTimeline
        plan={makePlan()}
        satellites={[{ id: 99001, name: "SAR-DEMO-1", color: satelliteColor(0) }]}
        stations={new Map()}
        targets={new Map()}
        proposals={[]}
        severities={new Map()}
        onSelect={() => {}}
        editable
        onMove={() => {}}
        now={new Date("2026-12-10T09:45:00Z")}
        view={view}
        onViewChange={() => {}}
        faults={[SAFE, OUTAGE]}
      />,
    );
    const band = screen.getAllByTestId("fault-band").find((b) => b.dataset.kind === "safe_mode");
    expect(band).toBeDefined();
    expect(screen.getByText("SAFE MODE")).toBeInTheDocument();
    const contact = screen.getByTestId("contact-bar");
    expect(contact.dataset.fault).toBe("station_outage");
  });
});

describe("faults outside the visible window", () => {
  it("marks every fault in the plan on the overview strip", () => {
    const later: Fault = { id: "FLT-3", kind: "payload_fault", satelliteId: 99001, from: "2026-12-10T20:00:00Z", end: "2026-12-10T21:00:00Z", status: "scheduled" };
    render(
      <PlanTimeline
        plan={makePlan()}
        satellites={[{ id: 99001, name: "SAR-DEMO-1", color: satelliteColor(0) }]}
        stations={new Map()}
        targets={new Map()}
        proposals={[]}
        severities={new Map()}
        onSelect={() => {}}
        editable
        onMove={() => {}}
        now={new Date("2026-12-10T09:45:00Z")}
        view={view}
        onViewChange={() => {}}
        faults={[SAFE, later]}
      />,
    );
    // Not in the 09:30–11:30 view, so no band on the row...
    expect(screen.getAllByTestId("fault-band").map((b) => b.dataset.kind)).not.toContain("payload_fault");
    // ...but the overview shows it, with its window.
    const marks = screen.getAllByTestId("overview-fault");
    expect(marks.map((m) => m.dataset.kind)).toEqual(["safe_mode", "payload_fault"]);
    expect(marks[1]!.textContent).toBe("PAYLOAD FAULT · 20:00–21:00Z");
  });
});

describe("inspector explains faults on the selected activity", () => {
  const props = {
    satelliteName: () => "SAR-DEMO-1",
    targets: new Map(),
    stations: new Map(),
    issues: [],
    commands: [],
    editable: true,
    onMove: () => {},
    onDelete: () => {},
  };

  it("shows the fault window and how to fix it in a revision", () => {
    const payload: Fault = { id: "FLT-5", kind: "payload_fault", satelliteId: 99001, from: "2026-12-10T09:50:00Z", end: "2026-12-10T10:40:00Z", reason: "SAR TX overcurrent", status: "active" };
    render(<Inspector {...props} activity={makeActivity()} faults={[payload, OUTAGE]} />);
    const box = screen.getByRole("region", { name: "Faults affecting this activity" });
    expect(box).toHaveTextContent("PAYLOAD FAULT");
    expect(box).toHaveTextContent("09:50–10:40Z");
    expect(box).toHaveTextContent("SAR TX overcurrent");
    expect(box).toHaveTextContent("move it after 10:40Z or re-task the order to another satellite");
    // The svb outage does not touch an acquisition.
    expect(box).not.toHaveTextContent("STATION OUTAGE");
  });

  it("points contacts at a faulty station to another station", () => {
    render(<Inspector {...props} activity={makeActivity({ id: "A-2", type: "downlink", stationId: "svb", start: "2026-12-10T10:20:00Z", end: "2026-12-10T10:26:00Z" })} faults={[OUTAGE]} />);
    expect(screen.getByRole("region", { name: "Faults affecting this activity" })).toHaveTextContent("Auto-schedule contacts to use another station");
  });

  it("says nothing when no fault touches the activity", () => {
    render(<Inspector {...props} activity={makeActivity()} faults={[OUTAGE]} />);
    expect(screen.queryByRole("region", { name: "Faults affecting this activity" })).not.toBeInTheDocument();
  });
});

describe("queued registration", () => {
  it("disables Register while the outbox entry is pending and explains why", () => {
    const plan = makePlan({ status: "approved", pendingRegistration: { requestedBy: "bob", requestedAt: "2026-12-10T09:00:00Z", attempts: 2 } });
    const a = planActions(plan, "bob");
    expect(a.register.enabled).toBe(false);
    expect(a.register.reason).toMatch(/queued \(attempt 2\).*retried automatically/);
  });
});

describe("sign-in", () => {
  const base: SessionState = {
    operator: "",
    authEnabled: true,
    accounts: ["alice", "bob"],
    loaded: true,
    login: vi.fn().mockResolvedValue(undefined),
    logout: vi.fn().mockResolvedValue(undefined),
    setLocalOperator: vi.fn(),
  };

  it("signs in with an account and password instead of a free-text name", async () => {
    const login = vi.fn().mockResolvedValue(undefined);
    render(<OperatorControl session={{ ...base, login }} />);
    expect(screen.queryByLabelText("Operator name")).not.toBeInTheDocument();
    await userEvent.selectOptions(screen.getByLabelText("Sign in as"), "bob");
    await userEvent.type(screen.getByLabelText("Password"), "bob");
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(login).toHaveBeenCalledWith("bob", "bob");
  });

  it("shows wrong-password errors", async () => {
    const login = vi.fn().mockRejectedValue(new Error("unknown user or wrong password"));
    render(<OperatorControl session={{ ...base, login }} />);
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("wrong password");
  });

  it("sends the session token instead of a self-declared operator", async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ id: "FLT-9" }, 201));
    vi.stubGlobal("fetch", fetchMock);
    setToken("tok-123");
    await api.injectFault("mallory", { kind: "payload_fault", satelliteId: 99001, durationMinutes: 0 });
    const headers = fetchMock.mock.calls[0]![1].headers as Record<string, string>;
    expect(headers.Authorization).toBe("Bearer tok-123");
    expect(headers["X-Operator"]).toBeUndefined();
  });
});

describe("PlanWorkspace with faults", () => {
  function fakeApi(plan: PlanView, faults: Fault[], register?: () => Response) {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        const key = `${init.method ?? "GET"} ${url.split("?")[0]}`;
        if (key === "GET /api/v1/plans") return json([plan]);
        if (key === `GET /api/v1/plans/${plan.id}`) return json(plan);
        if (key === `GET /api/v1/plans/${plan.id}/commands`) return json({ checksum: "c".repeat(64), preview: false, commands: [] });
        if (key === "GET /api/v1/faults") return json(faults);
        if (key === "GET /api/v1/targets") return json([]);
        if (key === "GET /api/v1/groundstations") return json(STATIONS);
        if (key === "GET /api/v1/satellites") return json([makeSatellite()]);
        if (key === `POST /api/v1/plans/${plan.id}/register` && register) return register();
        return json({ error: { code: "not_found", message: key } }, 404);
      }),
    );
  }

  it("lists known faults that affect the plan window", async () => {
    fakeApi(makePlan(), [SAFE]);
    render(<PlanWorkspace operator="alice" now={new Date("2026-12-10T08:00:00Z")} />);
    const banner = await screen.findByRole("note", { name: "Faults affecting this plan" });
    expect(banner).toHaveTextContent("SAFE MODE · SAR-DEMO-1");
  });

  it("explains a queued registration when the control system is down", async () => {
    const approved = makePlan({ status: "approved", approvedBy: "bob", validation: { errors: 0, warnings: 0, issues: [], storage: [] } });
    fakeApi(approved, [], () => json({ ...approved, pendingRegistration: { requestedBy: "bob", requestedAt: "2026-12-10T08:00:00Z", attempts: 1 } }, 202));
    render(<PlanWorkspace operator="bob" now={new Date("2026-12-10T08:00:00Z")} />);
    await userEvent.click(await screen.findByRole("button", { name: "Register to SCS" }));
    await waitFor(() => expect(screen.getByText(/registration queued \(attempt 1\)/i)).toBeInTheDocument());
    expect(screen.getByText(/retried automatically/)).toBeInTheDocument();
  });
});

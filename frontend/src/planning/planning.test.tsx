import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { planActions, plannedOrders, severityByActivity, shiftActivity } from "./rules";
import { PlanTimeline, type TimelineSatellite } from "./PlanTimeline";
import { IssuesPanel, CommandTable, HistoryPanel } from "./Panels";
import { Inspector } from "./Inspector";
import { makeActivity, makePlan, TARGETS } from "../test/planFixtures";
import { satelliteColor } from "../lib/colors";

describe("planActions", () => {
  const clean = makePlan({ validation: { errors: 0, warnings: 1, issues: [], storage: [] } });

  it("lets the author edit but not approve their own draft (four-eyes)", () => {
    const a = planActions(clean, "alice");
    expect(a.edit.enabled).toBe(true);
    expect(a.approve.enabled).toBe(false);
    expect(a.approve.reason).toMatch(/Four-eyes/);
  });

  it("lets another operator approve a draft with no errors", () => {
    expect(planActions(clean, "bob").approve).toEqual({ enabled: true });
  });

  it("blocks approval while errors remain, even for a reviewer", () => {
    expect(planActions(makePlan(), "bob").approve.reason).toMatch(/1 validation error/);
  });

  it("freezes approved plans and only allows register / revise", () => {
    const a = planActions(makePlan({ status: "approved" }), "bob");
    expect(a.edit.enabled).toBe(false);
    expect(a.register.enabled).toBe(true);
    expect(a.revise.enabled).toBe(true);
    expect(a.approve.enabled).toBe(false);
  });

  it("requires an operator name", () => {
    expect(planActions(clean, "  ").edit.reason).toMatch(/operator name/);
  });
});

describe("rule helpers", () => {
  it("keeps the worst severity per activity", () => {
    const m = severityByActivity([
      { severity: "warning", code: "a", message: "", activityIds: ["X"] },
      { severity: "error", code: "b", message: "", activityIds: ["X", "Y"] },
      { severity: "warning", code: "c", message: "", activityIds: ["X"] },
    ]);
    expect(m.get("X")).toBe("error");
    expect(m.get("Y")).toBe("error");
  });

  it("shifts activities in whole seconds", () => {
    const { start, end } = shiftActivity(makeActivity(), 10_400);
    expect(start.toISOString()).toBe("2026-12-10T10:00:10.000Z");
    expect(end.toISOString()).toBe("2026-12-10T10:00:40.000Z");
  });

  it("lists orders already in the plan", () => {
    expect([...plannedOrders(makePlan())]).toEqual(["ORD-101"]);
  });
});

describe("PlanTimeline", () => {
  const sats: TimelineSatellite[] = [{ id: 99001, name: "SAR-DEMO-1", color: satelliteColor(0) }];
  const view: [Date, Date] = [new Date("2026-12-10T09:30:00Z"), new Date("2026-12-10T11:30:00Z")];

  function setup(editable = true) {
    const onMove = vi.fn();
    const onSelect = vi.fn();
    const plan = makePlan();
    render(
      <PlanTimeline
        plan={plan}
        satellites={sats}
        stations={new Map()}
        targets={new Map(TARGETS.map((t) => [t.id, t]))}
        proposals={[{ activity: makeActivity({ id: "P-1", type: "downlink", stationId: "svb", start: "2026-12-10T10:31:00Z", end: "2026-12-10T10:36:00Z" }), reason: "drains 6 GB" }]}
        severities={severityByActivity(plan.validation.issues)}
        selectedId={undefined}
        onSelect={onSelect}
        editable={editable}
        onMove={onMove}
        now={new Date("2026-12-10T09:45:00Z")}
        view={view}
        onViewChange={() => {}}
      />,
    );
    return { onMove, onSelect };
  }

  it("draws activities, contacts and proposals with validation state", () => {
    setup();
    const bars = screen.getAllByTestId("activity-bar");
    expect(bars).toHaveLength(2);
    expect(bars.find((b) => b.dataset.id === "A-2")).toHaveAttribute("data-severity", "error");
    expect(bars.find((b) => b.dataset.id === "A-1")).toHaveAttribute("data-severity", "warning");
    expect(screen.getAllByTestId("contact-bar")).toHaveLength(1);
    expect(screen.getByTestId("proposal-bar")).toBeInTheDocument();
  });

  it("selects on click and nudges with the arrow keys", async () => {
    const { onMove, onSelect } = setup();
    const bar = screen.getAllByTestId("activity-bar")[0]!;
    fireEvent.pointerDown(bar, { clientX: 300, pointerId: 1 });
    fireEvent.pointerUp(bar, { clientX: 300, pointerId: 1 });
    expect(onSelect).toHaveBeenCalledWith("A-1");
    expect(onMove).not.toHaveBeenCalled();

    bar.focus();
    await userEvent.keyboard("{ArrowRight}");
    const [, start] = onMove.mock.calls[0]!;
    expect((start as Date).toISOString()).toBe("2026-12-10T10:00:10.000Z");
  });

  it("reschedules by dragging", () => {
    const { onMove } = setup();
    const bar = screen.getAllByTestId("activity-bar")[0]!;
    fireEvent.pointerDown(bar, { clientX: 300, pointerId: 1 });
    fireEvent.pointerMove(bar, { clientX: 340, pointerId: 1 });
    fireEvent.pointerUp(bar, { clientX: 340, pointerId: 1 });
    expect(onMove).toHaveBeenCalledTimes(1);
    const [activity, start, end] = onMove.mock.calls[0]!;
    expect(activity.id).toBe("A-1");
    const shift = (start as Date).getTime() - Date.parse("2026-12-10T10:00:00Z");
    expect(shift).toBeGreaterThan(0);
    expect(shift % 1000).toBe(0); // whole seconds
    expect((end as Date).getTime() - (start as Date).getTime()).toBe(30_000); // duration preserved
  });

  it("does not allow moving a frozen plan", async () => {
    const { onMove } = setup(false);
    const bar = screen.getAllByTestId("activity-bar")[0]!;
    fireEvent.pointerDown(bar, { clientX: 300, pointerId: 1 });
    fireEvent.pointerMove(bar, { clientX: 360, pointerId: 1 });
    fireEvent.pointerUp(bar, { clientX: 360, pointerId: 1 });
    bar.focus();
    await userEvent.keyboard("{ArrowLeft}");
    expect(onMove).not.toHaveBeenCalled();
  });
});

describe("locked and executed activities", () => {
  it("cannot drag or nudge a locked activity even in an editable draft", async () => {
    const onMove = vi.fn();
    const plan = makePlan({ activities: [makeActivity({ locked: true })] });
    render(
      <PlanTimeline
        plan={plan}
        satellites={[{ id: 99001, name: "SAR-DEMO-1", color: satelliteColor(0) }]}
        stations={new Map()}
        targets={new Map()}
        proposals={[]}
        severities={new Map()}
        onSelect={() => {}}
        editable
        onMove={onMove}
        now={new Date("2026-12-10T09:45:00Z")}
        view={[new Date("2026-12-10T09:30:00Z"), new Date("2026-12-10T11:30:00Z")]}
        onViewChange={() => {}}
        states={{ "A-1": "completed" }}
      />,
    );
    const bar = screen.getByTestId("activity-bar");
    expect(bar).toHaveClass("locked");
    expect(bar).toHaveClass("st-completed");
    expect(bar.getAttribute("aria-label")).toMatch(/completed, locked/);
    fireEvent.pointerDown(bar, { clientX: 300, pointerId: 1 });
    fireEvent.pointerMove(bar, { clientX: 360, pointerId: 1 });
    fireEvent.pointerUp(bar, { clientX: 360, pointerId: 1 });
    bar.focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(onMove).not.toHaveBeenCalled();
  });

  it("shows what an uplink carries and hides edit controls for committed work", () => {
    const uplink = makeActivity({ id: "U-1", type: "uplink", stationId: "svb", targetId: undefined });
    const cmd = (activityId: string, seq: number) => ({ seq, time: "2026-12-10T10:00:00Z", satelliteId: 99001, activityId, uplinkId: "U-1", opcode: "X", params: [] });
    const { rerender } = render(
      <Inspector
        activity={uplink}
        satelliteName={() => "SAR-DEMO-1"}
        targets={new Map()}
        stations={new Map()}
        issues={[]}
        commands={[]}
        allCommands={[cmd("A-1", 1), cmd("A-1", 2), cmd("A-2", 3)]}
        editable
        onMove={() => {}}
        onDelete={() => {}}
      />,
    );
    expect(screen.getByText("3 commands for 2 activities")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();

    rerender(
      <Inspector
        activity={makeActivity({ locked: true })}
        satelliteName={() => "SAR-DEMO-1"}
        targets={new Map()}
        stations={new Map()}
        issues={[]}
        commands={[]}
        editable
        onMove={() => {}}
        onDelete={() => {}}
      />,
    );
    expect(screen.getByText(/committed/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });
});

describe("panels", () => {
  it("jumps to the activity behind an issue", async () => {
    const onSelect = vi.fn();
    render(<IssuesPanel issues={makePlan().validation.issues} onSelect={onSelect} />);
    await userEvent.click(screen.getByText(/not visible from Svalbard/));
    expect(onSelect).toHaveBeenCalledWith("A-2");
  });

  it("marks preview vs frozen command sequences", () => {
    const seq = { checksum: "a".repeat(64), preview: true, commands: [{ seq: 1, time: "2026-12-10T09:59:10Z", satelliteId: 99001, activityId: "A-1", opcode: "ATT_SLEW", params: [{ key: "pointing", value: "TARGET" }] }] };
    const { rerender } = render(<CommandTable seq={seq} nameOf={() => "SAR-DEMO-1"} highlightActivity="A-1" />);
    expect(screen.getByText(/PREVIEW/)).toBeInTheDocument();
    expect(screen.getByText("ATT_SLEW").closest("tr")).toHaveClass("hl");
    rerender(<CommandTable seq={{ ...seq, preview: false }} nameOf={() => "SAR-DEMO-1"} />);
    expect(screen.getByText(/FROZEN/)).toBeInTheDocument();
  });

  it("shows revision changes and the audit trail", () => {
    render(
      <HistoryPanel
        parentId="PLN-0001"
        audit={[{ time: "2026-12-10T08:00:00Z", actor: "bob", action: "activity_moved", detail: "A-1 imaging", version: 4 }]}
        diff={[{ kind: "modified", activityId: "A-1", before: makeActivity(), after: makeActivity({ start: "2026-12-10T10:00:10Z", end: "2026-12-10T10:00:40Z" }), fields: ["start", "end"] }]}
      />,
    );
    expect(screen.getByText("Changes vs PLN-0001 (1)")).toBeInTheDocument();
    expect(screen.getByText("10:00:10–10:00:40")).toBeInTheDocument();
    expect(screen.getByText("activity moved")).toBeInTheDocument();
  });
});

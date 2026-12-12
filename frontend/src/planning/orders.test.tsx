import { describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { OrderPanel } from "./OrderPanel";
import { utcDate } from "../lib/format";
import type { Target } from "../api/planTypes";

const ORDERS: Target[] = [
  {
    id: "ORD-101",
    name: "Tokyo Bay port",
    customer: "Maritime",
    lat: 35.45,
    lon: 139.82,
    priority: 1,
    mode: "spotlight",
    plans: [
      { planId: "PLN-0001", name: "Daily operation plan", revision: 1, status: "registered", acquisitions: 1, first: "2026-12-12T10:55:00Z" },
      { planId: "PLN-0003", name: "Afternoon plan", revision: 1, status: "draft", acquisitions: 2, first: "2026-12-12T16:58:00Z" },
    ],
  },
  { id: "ORD-105", name: "Rondônia forest", customer: "NGO", lat: -10.8, lon: -62.9, priority: 3, mode: "stripmap", plans: [] },
];

function panel(over: Partial<Parameters<typeof OrderPanel>[0]> = {}) {
  const props = {
    targets: ORDERS,
    planned: new Set<string>(),
    onSelectTarget: vi.fn(),
    opportunities: undefined,
    loadingOpps: false,
    canAdd: true,
    onHover: vi.fn(),
    onAdd: vi.fn(),
    currentPlanId: "PLN-0003",
    onOpenPlan: vi.fn(),
    onCreate: vi.fn().mockResolvedValue(undefined),
    ...over,
  };
  render(<OrderPanel {...props} />);
  return props;
}

describe("order book", () => {
  it("shows every plan an order is bound to, highlights the open plan and opens another", async () => {
    const p = panel();
    const chips = within(screen.getByLabelText("Plans imaging Tokyo Bay port")).getAllByRole("button");
    expect(chips.map((c) => c.textContent)).toEqual(["PLN-0001 · reg", "PLN-0003 · draft ×2"]);
    expect(chips[1]).toHaveAttribute("aria-current", "true");
    expect(chips[0]).toHaveAttribute("title", expect.stringContaining("Daily operation plan · rev 1 · registered"));
    await userEvent.click(chips[0]!);
    expect(p.onOpenPlan).toHaveBeenCalledWith("PLN-0001");
  });

  it("flags orders that are not in any plan", () => {
    panel();
    expect(within(screen.getByLabelText("Plans imaging Rondônia forest")).getByText("not planned")).toBeInTheDocument();
    expect(screen.getByText("1 order is not in any plan yet.")).toBeInTheDocument();
  });

  it("creates a customer order from the form", async () => {
    const p = panel();
    await userEvent.click(screen.getByRole("button", { name: "+ New order" }));
    const form = screen.getByRole("form", { name: "New customer order" });
    await userEvent.type(within(form).getByLabelText("Order name"), "Osaka bay reclamation");
    await userEvent.type(within(form).getByLabelText("Customer"), "Port authority");
    await userEvent.type(within(form).getByLabelText("Latitude °"), "134");
    await userEvent.type(within(form).getByLabelText("Longitude °"), "135.25");
    await userEvent.click(within(form).getByRole("button", { name: "Create order" }));
    // Checked before it reaches the server.
    expect(within(form).getByRole("alert")).toHaveTextContent("Latitude must be between -90 and 90");
    expect(p.onCreate).not.toHaveBeenCalled();

    await userEvent.clear(within(form).getByLabelText("Latitude °"));
    await userEvent.type(within(form).getByLabelText("Latitude °"), "34.62");
    await userEvent.selectOptions(within(form).getByLabelText("Imaging mode"), "spotlight");
    await userEvent.click(within(form).getByRole("button", { name: "Create order" }));
    expect(p.onCreate).toHaveBeenCalledWith({ name: "Osaka bay reclamation", customer: "Port authority", lat: 34.62, lon: 135.25, priority: 2, mode: "spotlight" });
    expect(screen.queryByRole("form", { name: "New customer order" })).not.toBeInTheDocument();
  });

  it("shows server errors such as a duplicate name", async () => {
    panel({ onCreate: vi.fn().mockRejectedValue(new Error('an order named "Tokyo Bay port" already exists (ORD-101)')) });
    await userEvent.click(screen.getByRole("button", { name: "+ New order" }));
    const form = screen.getByRole("form", { name: "New customer order" });
    await userEvent.type(within(form).getByLabelText("Order name"), "Tokyo Bay port");
    await userEvent.type(within(form).getByLabelText("Customer"), "Maritime");
    await userEvent.type(within(form).getByLabelText("Latitude °"), "35");
    await userEvent.type(within(form).getByLabelText("Longitude °"), "139");
    await userEvent.click(within(form).getByRole("button", { name: "Create order" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("already exists");
  });

  it("needs a signed-in operator to add orders", () => {
    panel({ canCreate: false, createDisabledReason: "Sign in to add orders" });
    expect(screen.getByRole("button", { name: "+ New order" })).toBeDisabled();
  });
});

describe("header clock", () => {
  it("formats the UTC calendar date", () => {
    expect(utcDate(new Date("2026-12-12T23:59:59Z"))).toBe("Sat Dec 12");
    expect(utcDate("2026-12-13T00:00:01Z")).toBe("Sun Dec 13");
  });
});

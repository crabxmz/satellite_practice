import { expect, test, type Page } from "@playwright/test";

/** Picks the plan whose dropdown label matches, waiting for it to appear. */
async function selectPlan(page: Page, label: RegExp) {
  const select = page.locator(".plan-select select");
  const option = select.locator("option", { hasText: label });
  await expect(option).toHaveCount(1);
  await select.selectOption((await option.getAttribute("value")) ?? "");
}

// The daily path: finish a draft, have a second operator approve it,
// register it with the satellite control system and see it in Operations.
test("complete a plan, approve with four eyes, register, monitor", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: "Planning" }).click();
  await page.getByLabel("Operator name").fill("alice");

  // The seeded draft has acquisitions but no ground contacts yet.
  await selectPlan(page, /Next-day plan/);
  await expect(page.locator(".chip").filter({ hasText: /errors/ })).not.toHaveText("0 errors");

  // Automation proposes uplinks and downlinks; the planner accepts them.
  await page.getByRole("button", { name: /Auto-schedule contacts/ }).click();
  await page.getByRole("button", { name: /^Accept \d+ contacts$/ }).click();
  await expect(page.locator(".chip").filter({ hasText: /errors/ })).toHaveText("0 errors");

  // The author cannot approve; the UI says why and offers to switch operator.
  await expect(page.getByRole("button", { name: "Approve" })).toBeDisabled();
  await expect(page.locator(".review-callout")).toContainText("different operator");
  await page.getByRole("button", { name: "Switch operator" }).click();
  await page.getByLabel("Operator name").fill("bob");

  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByText("Plan approved")).toBeVisible();
  await expect(page.getByText(/Register by .* left/)).toBeVisible();

  await page.getByRole("button", { name: "Register to SCS" }).click();
  await expect(page.getByText("Command sequence registered")).toBeVisible();
  await expect(page.locator(".status-badge").first()).toHaveText(/registered/i);

  // Operations shows the plan, its uplink batches and telemetry.
  await page.getByRole("button", { name: "Operations" }).click();
  await selectPlan(page, /Next-day plan · rev 1 · registered/);
  await expect(page.locator(".chip.state").first()).toContainText("planned");
  await expect(page.getByRole("table", { name: "Uplink batches" }).getByRole("row")).not.toHaveCount(1);
  await expect(page.getByRole("table", { name: "Event log" })).toContainText("registered");
});

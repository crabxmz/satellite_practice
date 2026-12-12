import { expect, test, type Page } from "@playwright/test";

/** Picks the plan whose dropdown label matches, waiting for it to appear. */
async function selectPlan(page: Page, label: RegExp) {
  const select = page.locator(".plan-select select");
  const option = select.locator("option", { hasText: label });
  await expect(option).toHaveCount(1);
  await select.selectOption((await option.getAttribute("value")) ?? "");
}

/** Signs in as a demo operator (password = username). */
async function signIn(page: Page, user: string) {
  const switchButton = page.getByRole("button", { name: "Switch", exact: true });
  if (await switchButton.isVisible()) await switchButton.click();
  await page.getByLabel("Sign in as").selectOption(user);
  await page.getByLabel("Password").fill(user);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByLabel("Signed in operator")).toContainText(user);
}

// The daily path: finish a draft, have a second operator approve it,
// register it with the satellite control system and see it in Operations.
test("complete a plan, approve with four eyes, register, monitor", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: "Planning" }).click();
  await signIn(page, "alice");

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
  // Switching operator means signing in as that person: identity comes from the server.
  await signIn(page, "bob");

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

// A spacecraft fault: injected in Operations, it shows up in telemetry, on
// the timelines and in the plan validation, with its runbook.
test("a safe-mode fault is marked in operations and planning", async ({ page }) => {
  await page.goto("/");
  await signIn(page, "ops");
  await page.getByRole("button", { name: "Operations" }).click();

  const faults = page.getByRole("region", { name: "Faults" });
  await faults.getByLabel("Fault type").selectOption("safe_mode");
  await faults.getByLabel("Fault duration").selectOption("0");
  await faults.getByLabel("Reason").fill("battery undervoltage");
  await faults.getByRole("button", { name: "Inject fault" }).click();

  await expect(page.getByLabel("Spacecraft telemetry")).toContainText("SAFE");
  await expect(page.getByRole("list", { name: "Open faults" })).toContainText("SAFE MODE");
  await expect(page.locator('[data-testid="fault-band"][data-kind="safe_mode"]').first()).toBeVisible();

  await page.getByRole("button", { name: "Planning" }).click();
  await expect(page.getByRole("note", { name: "Faults affecting this plan" })).toContainText("SAFE MODE");
  // The planning chart marks it too: overview strip (whole plan) and the row band.
  await expect(page.locator('[data-testid="overview-fault"][data-kind="safe_mode"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="fault-band"][data-kind="safe_mode"]').first()).toBeVisible();

  // Resolving it clears the marks.
  await page.getByRole("button", { name: "Operations" }).click();
  await page.getByRole("list", { name: "Open faults" }).getByRole("button", { name: "Resolve" }).click();
  await expect(page.getByRole("list", { name: "Open faults" })).toContainText("No open faults");
  await expect(page.getByLabel("Spacecraft telemetry")).not.toContainText("SAFE");
});

import type { Activity, Issue, PlanView, Severity } from "../api/planTypes";

export interface ActionState {
  enabled: boolean;
  /** Why the action is disabled, shown as a tooltip and hint. */
  reason?: string;
  /** Approval is blocked only because the current operator edited the plan. */
  fourEyes?: boolean;
}

export interface PlanActions {
  edit: ActionState;
  approve: ActionState;
  register: ActionState;
  revise: ActionState;
}

/**
 * Decides which workflow actions the current operator may take. The backend
 * enforces the same rules. Showing them in the UI with a reason stops
 * operators from clicking into an error.
 */
export function planActions(plan: PlanView | undefined, operator: string, now: Date = new Date()): PlanActions {
  const off = (reason: string): ActionState => ({ enabled: false, reason });
  if (!plan) {
    const none = off("No plan selected");
    return { edit: none, approve: none, register: none, revise: none };
  }
  if (!operator.trim()) {
    const none = off("Enter your operator name first");
    return { edit: none, approve: none, register: none, revise: none };
  }

  const draft = plan.status === "draft";
  const edit = draft ? { enabled: true } : off(`Plan is ${plan.status}; create a revision to change it`);

  let approve: ActionState = { enabled: true };
  if (!draft) approve = off(`Plan is already ${plan.status}`);
  else if (plan.activities.length === 0) approve = off("Plan has no activities");
  else if (plan.validation.errors > 0) approve = off(`${plan.validation.errors} validation error(s) must be fixed first`);
  else if (plan.contributors.includes(operator))
    approve = { ...off(`Four-eyes rule: you edited this revision, so another operator must approve it`), fourEyes: true };

  let register: ActionState = plan.status === "approved" ? { enabled: true } : off("Only approved plans can be registered");
  if (plan.status === "approved" && plan.registerBy && now.getTime() > Date.parse(plan.registerBy))
    register = off("Registration window closed: the first uplink pass is too close. Create a revision to re-plan.");
  if (plan.status === "approved" && plan.pendingRegistration)
    register = off(
      `Registration queued (attempt ${plan.pendingRegistration.attempts}): the control system is unreachable. It is retried automatically; no need to click again.`,
    );
  const revise =
    plan.status === "approved" || plan.status === "registered"
      ? { enabled: true }
      : off(plan.status === "draft" ? "Drafts are edited directly" : "Superseded plans cannot be revised");

  return { edit, approve, register, revise };
}

/** Worst issue severity per activity ID, used to outline bars on the timeline. */
export function severityByActivity(issues: Issue[]): Map<string, Severity> {
  const out = new Map<string, Severity>();
  for (const i of issues) {
    for (const id of i.activityIds) {
      if (out.get(id) !== "error") out.set(id, i.severity);
    }
  }
  return out;
}

/** Shifts an activity by `deltaMs`, rounded to whole seconds (the planning resolution). */
export function shiftActivity(a: Activity, deltaMs: number): { start: Date; end: Date } {
  const d = Math.round(deltaMs / 1000) * 1000;
  return { start: new Date(Date.parse(a.start) + d), end: new Date(Date.parse(a.end) + d) };
}

/** Orders that already have an acquisition in the plan. */
export function plannedOrders(plan: PlanView | undefined): Set<string> {
  return new Set((plan?.activities ?? []).filter((a) => a.type === "imaging" && a.targetId).map((a) => a.targetId!));
}

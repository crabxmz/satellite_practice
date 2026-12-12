import type { ApiErrorBody, GroundStation, GroundTrack, PassesResponse, Satellite } from "./types";
import { getToken } from "../lib/session";
import type {
  Alert,
  Fault,
  FaultKind,
  FaultSpec,
  Session,
  SpacecraftState,
  Change,
  Execution,
  Outage,
  CommandSequence,
  Issue,
  Limits,
  NewActivity,
  Opportunity,
  PlanSummary,
  PlanView,
  Proposal,
  Target,
  NewOrder,
} from "./planTypes";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    /** Validation issues that blocked an approval (422 approval_blocked). */
    readonly issues: Issue[] = [],
  ) {
    super(message);
    this.name = "ApiError";
  }
}

type Query = Record<string, string | number | undefined>;

export function buildUrl(path: string, query: Query = {}): string {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== "") params.set(k, String(v));
  }
  const qs = params.toString();
  return `/api/v1${path}${qs ? `?${qs}` : ""}`;
}

async function request<T>(
  method: string,
  path: string,
  opts: { query?: Query; body?: unknown; operator?: string; signal?: AbortSignal } = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  const token = getToken();
  if (token) headers["Authorization"] = `Bearer ${token}`;
  // Only used when the server runs without authentication (development).
  else if (opts.operator) headers["X-Operator"] = opts.operator;
  let res: Response;
  try {
    res = await fetch(buildUrl(path, opts.query), {
      method,
      signal: opts.signal,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    });
  } catch (err) {
    if ((err as Error).name === "AbortError") throw err;
    throw new ApiError(0, "network", "Cannot reach the API server");
  }
  if (!res.ok) {
    let code = "http_error";
    let message = `${res.status} ${res.statusText}`;
    let issues: Issue[] = [];
    try {
      const body = (await res.json()) as ApiErrorBody & { issues?: Issue[] };
      code = body.error.code;
      message = body.error.message;
      issues = body.issues ?? [];
    } catch {
      // The body was not our JSON error shape; keep the HTTP status text.
    }
    throw new ApiError(res.status, code, message, issues);
  }
  return (await res.json()) as T;
}

const getJSON = <T,>(path: string, query?: Query, signal?: AbortSignal) => request<T>("GET", path, { query, signal });

const iso = (d: Date) => d.toISOString().replace(/\.\d{3}Z$/, "Z");

export const api = {
  satellites: (signal?: AbortSignal) => getJSON<Satellite[]>("/satellites", undefined, signal),

  groundTrack: (id: number, opts: { start: Date; durationMin: number; stepSec: number }, signal?: AbortSignal) =>
    getJSON<GroundTrack>(
      `/satellites/${id}/groundtrack`,
      { start: opts.start.toISOString().replace(/\.\d{3}Z$/, "Z"), duration: `${opts.durationMin}m`, step: `${opts.stepSec}s` },
      signal,
    ),

  groundStations: (signal?: AbortSignal) => getJSON<GroundStation[]>("/groundstations", undefined, signal),

  passes: (opts: { start: Date; durationHours: number; satellite?: number; station?: string }, signal?: AbortSignal) =>
    getJSON<PassesResponse>(
      "/passes",
      {
        start: opts.start.toISOString().replace(/\.\d{3}Z$/, "Z"),
        duration: `${opts.durationHours}h`,
        satellite: opts.satellite,
        station: opts.station,
      },
      signal,
    ),

  // --- planning ---
  targets: (signal?: AbortSignal) => getJSON<Target[]>("/targets", undefined, signal),
  limits: (signal?: AbortSignal) => getJSON<Limits>("/limits", undefined, signal),
  opportunities: (target: string, start: Date, durationHours: number, signal?: AbortSignal) =>
    getJSON<Opportunity[]>("/opportunities", { target, start: iso(start), duration: `${durationHours}h` }, signal),
  plans: (signal?: AbortSignal) => getJSON<PlanSummary[]>("/plans", undefined, signal),
  plan: (id: string, signal?: AbortSignal) => getJSON<PlanView>(`/plans/${id}`, undefined, signal),
  createPlan: (operator: string, body: { name: string; start: Date; durationHours: number }) =>
    request<PlanView>("POST", "/plans", { operator, body: { ...body, start: iso(body.start) } }),
  addActivities: (operator: string, planId: string, version: number, activities: NewActivity[]) =>
    request<PlanView>("POST", `/plans/${planId}/activities`, { operator, body: { version, activities } }),
  moveActivity: (operator: string, planId: string, version: number, activityId: string, start: Date, end: Date) =>
    request<PlanView>("PATCH", `/plans/${planId}/activities/${activityId}`, {
      operator,
      body: { version, start: iso(start), end: iso(end) },
    }),
  deleteActivity: (operator: string, planId: string, version: number, activityId: string) =>
    request<PlanView>("DELETE", `/plans/${planId}/activities/${activityId}`, { operator, query: { version } }),
  proposeContacts: (operator: string, planId: string) =>
    request<Proposal[]>("POST", `/plans/${planId}/proposals/contacts`, { operator }),
  execution: (planId: string, signal?: AbortSignal) => getJSON<Execution>(`/plans/${planId}/execution`, undefined, signal),
  outages: (signal?: AbortSignal) => getJSON<Outage[]>("/outages", undefined, signal),
  addOutage: (operator: string, body: { stationId: string; from: Date; to: Date; reason: string }) =>
    request<Outage>("POST", "/outages", { operator, body: { ...body, from: iso(body.from), to: iso(body.to) } }),
  removeOutage: (operator: string, id: string) => request<{ status: string }>("DELETE", `/outages/${id}`, { operator }),
  orbitUpdate: (operator: string, satelliteId: number, alongTrackShiftSec: number) =>
    request<{ noradId: number }>("POST", `/satellites/${satelliteId}/orbit-update`, { operator, body: { alongTrackShiftSec } }),
  // --- faults, telemetry, alerts, session ---
  faultCatalog: (signal?: AbortSignal) => getJSON<FaultSpec[]>("/faults/catalog", undefined, signal),
  faults: (signal?: AbortSignal) => getJSON<Fault[]>("/faults", undefined, signal),
  injectFault: (
    operator: string,
    body: { kind: FaultKind; satelliteId?: number; stationId?: string; from?: Date; durationMinutes: number; magnitude?: number; reason?: string },
  ) => request<Fault>("POST", "/faults", { operator, body: { ...body, from: body.from ? iso(body.from) : undefined } }),
  createOrder: (operator: string, body: NewOrder) => request<Target>("POST", "/targets", { operator, body }),
  resolveFault: (operator: string, id: string) => request<Fault>("POST", `/faults/${id}/resolve`, { operator }),
  spacecraft: (signal?: AbortSignal) => getJSON<SpacecraftState[]>("/spacecraft", undefined, signal),
  alerts: (signal?: AbortSignal) => getJSON<Alert[]>("/alerts", undefined, signal),
  ackAlert: (operator: string, id: number) => request<Alert>("POST", `/alerts/${id}/ack`, { operator }),
  session: (signal?: AbortSignal) => getJSON<Session>("/session", undefined, signal),
  login: (username: string, password: string) =>
    request<{ token: string; operator: string; expiresAt: string }>("POST", "/session", { body: { username, password } }),
  logout: () => request<{ status: string }>("DELETE", "/session"),
  clock: (signal?: AbortSignal) => getJSON<{ now: string; speed: number; dataSource?: string }>("/clock", undefined, signal),
  approve: (operator: string, planId: string, version: number) =>
    request<PlanView>("POST", `/plans/${planId}/approve`, { operator, body: { version } }),
  register: (operator: string, planId: string, version: number) =>
    request<PlanView>("POST", `/plans/${planId}/register`, { operator, body: { version } }),
  revise: (operator: string, planId: string) => request<PlanView>("POST", `/plans/${planId}/revisions`, { operator }),
  diff: (planId: string, signal?: AbortSignal) => getJSON<{ parentId?: string; changes: Change[] }>(`/plans/${planId}/diff`, undefined, signal),
  commands: (planId: string, signal?: AbortSignal) => getJSON<CommandSequence>(`/plans/${planId}/commands`, undefined, signal),
};

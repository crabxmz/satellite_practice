// Mirrors backend/internal/interface/httpapi/plan_dto.go.
import type { Pass } from "./types";

export type ActivityType = "imaging" | "downlink" | "uplink";
export type PlanStatus = "draft" | "approved" | "registered" | "superseded";
export type Severity = "error" | "warning";

export interface Target {
  id: string;
  name: string;
  customer: string;
  lat: number;
  lon: number;
  priority: number;
  mode: "stripmap" | "spotlight";
  /** Live (not superseded) plans that image this order, earliest first. */
  plans?: OrderPlanRef[];
  createdBy?: string;
}

export interface OrderPlanRef {
  planId: string;
  name: string;
  revision: number;
  status: PlanStatus;
  acquisitions: number;
  first: string;
}

export interface NewOrder {
  name: string;
  customer: string;
  lat: number;
  lon: number;
  priority: number;
  mode: "stripmap" | "spotlight";
}

export interface Limits {
  storageCapacityMB: number;
  imagingDataRateMBps: Record<string, number>;
  downlinkRateMBps: number;
  maxImagingSecPerOrbit: number;
  minIncidenceDeg: number;
  maxIncidenceDeg: number;
  slewMarginSec: number;
  minImagingSec: number;
  maxImagingSec: number;
  commandLeadTimeSec: number;
  tleWarnHours: number;
  tleStaleHours: number;
  commandTableSlots?: number;
  prepassCheckSec?: number;
}

export interface Opportunity {
  satelliteId: number;
  satelliteName: string;
  targetId: string;
  start: string;
  end: string;
  incidenceStartDeg: number;
  incidenceEndDeg: number;
  bestIncidenceDeg: number;
  suggestedStart: string;
  suggestedEnd: string;
}

export interface Activity {
  id: string;
  type: ActivityType;
  satelliteId: number;
  start: string;
  end: string;
  targetId?: string;
  mode?: string;
  stationId?: string;
  /** Committed on board by an earlier registration: read-only in revisions. */
  locked?: boolean;
}

export type NewActivity = Omit<Activity, "id" | "locked">;

export interface Issue {
  severity: Severity;
  code: string;
  message: string;
  activityIds: string[];
}

export interface StorageProfile {
  satelliteId: number;
  capacityMB: number;
  points: { time: string; usedMB: number }[];
}

export interface AuditEntry {
  time: string;
  actor: string;
  action: string;
  detail?: string;
  version: number;
}

export interface PlanSummary {
  id: string;
  name: string;
  parentId?: string;
  revision: number;
  status: PlanStatus;
  version: number;
  start: string;
  end: string;
  activityCount: number;
  createdBy: string;
  createdAt: string;
  updatedBy: string;
  updatedAt: string;
  contributors: string[];
  approvedBy?: string;
  approvedAt?: string;
  registeredBy?: string;
  registeredAt?: string;
  registrationId?: string;
  commandChecksum?: string;
  /** Outbox entry: registration accepted but not yet confirmed by the control system. */
  pendingRegistration?: { requestedBy: string; requestedAt: string; attempts: number; lastError?: string; lastAttempt?: string };
  /** Latest registration time (shortly before the first uplink pass). */
  registerBy?: string;
}

export interface PlanView extends PlanSummary {
  activities: Activity[];
  validation: { errors: number; warnings: number; issues: Issue[]; storage: StorageProfile[] };
  contacts: Pass[];
  audit: AuditEntry[];
}

export interface Proposal {
  activity: Activity;
  reason: string;
}

export interface Change {
  kind: "added" | "removed" | "modified";
  activityId: string;
  before?: Activity;
  after?: Activity;
  fields?: string[];
}

export interface Command {
  seq: number;
  time: string;
  satelliteId: number;
  activityId: string;
  uplinkId?: string;
  opcode: string;
  params: { key: string; value: string }[];
  state?: CommandState;
  detail?: string;
}

// --- execution ---

export type CommandState = "pending" | "on_board" | "executed" | "degraded" | "failed" | "skipped" | "cancelled";
export type ActivityState = "planned" | "on_board" | "in_progress" | "completed" | "degraded" | "failed" | "missed" | "cancelled" | "unknown";

export interface UplinkBatch {
  uplinkId: string;
  satelliteId: number;
  stationId: string;
  start: string;
  end: string;
  commands: number;
  state: "scheduled" | "on_board" | "partial" | "failed" | "cancelled";
  detail?: string;
}

export interface ExecEvent {
  time: string;
  registrationId: string;
  satelliteId?: number;
  activityId?: string;
  kind: string;
  severity?: Severity;
  message: string;
}

export interface Attention {
  severity: Severity;
  code: string;
  message: string;
  activityIds: string[];
  action?: "revise" | "resolve_fault";
  faultId?: string;
  runbook?: string[];
}

export interface Execution {
  planId: string;
  status: PlanStatus;
  asOf: string;
  states: Record<string, ActivityState>;
  summary: Partial<Record<ActivityState, number>>;
  attention: Attention[];
  batches: UplinkBatch[];
  commands: Command[];
  events: ExecEvent[];
}

export interface Outage {
  id: string;
  stationId: string;
  from: string;
  to: string;
  reason: string;
  createdBy?: string;
}

export interface CommandSequence {
  checksum: string;
  preview: boolean;
  commands: Command[];
}

// --- faults ---

export type FaultKind =
  | "station_outage"
  | "uplink_link_loss"
  | "downlink_degraded"
  | "partial_uplink"
  | "clock_drift"
  | "ephemeris_error"
  | "control_system_outage"
  | "payload_fault"
  | "recorder_degraded"
  | "safe_mode";

export interface FaultSpec {
  kind: FaultKind;
  title: string;
  category: string;
  scope: "station" | "satellite" | "system";
  severity: Severity;
  detection: string;
  effect: string;
  runbook: string[];
  magnitudeLabel?: string;
  magnitudeUnit?: string;
  magnitudeDefault?: number;
  magnitudeMin?: number;
  magnitudeMax?: number;
  instant?: boolean;
}

export interface Fault {
  id: string;
  kind: FaultKind;
  satelliteId?: number;
  stationId?: string;
  from: string;
  to?: string;
  /** Effective end (resolution or expected end); absent while open-ended. */
  end?: string;
  magnitude?: number;
  reason?: string;
  createdBy?: string;
  resolvedAt?: string;
  resolvedBy?: string;
  status: "scheduled" | "active" | "resolved" | "ended";
}

export interface SpacecraftState {
  satelliteId: number;
  mode: "NOMINAL" | "SAFE";
  storageMB: number;
  capacityMB: number;
  clockOffsetSec: number;
  payloadOk: boolean;
  /** Time-tagged commands waiting in the on-board table, of commandSlots. */
  commandsOnBoard?: number;
  commandSlots?: number;
  asOf: string;
  stale: boolean;
}

export interface Alert {
  id: number;
  time: string;
  planId: string;
  severity: Severity;
  code: string;
  message: string;
  faultId?: string;
  activityIds: string[];
  ackedBy?: string;
  ackedAt?: string;
}

export interface Session {
  authEnabled: boolean;
  operator: string;
  accounts?: string[];
}

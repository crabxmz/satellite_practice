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

export type CommandState = "pending" | "on_board" | "executed" | "failed" | "skipped" | "cancelled";
export type ActivityState = "planned" | "on_board" | "in_progress" | "completed" | "failed" | "missed" | "cancelled" | "unknown";

export interface UplinkBatch {
  uplinkId: string;
  satelliteId: number;
  stationId: string;
  start: string;
  end: string;
  commands: number;
  state: "scheduled" | "on_board" | "failed" | "cancelled";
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
  action?: "revise";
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

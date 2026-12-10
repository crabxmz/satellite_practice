// Mirrors backend/internal/interface/httpapi/plan_dto.go.
import type { Pass } from "./types";

export type ActivityType = "imaging" | "downlink";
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
}

export type NewActivity = Omit<Activity, "id">;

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
  opcode: string;
  params: { key: string; value: string }[];
}

export interface CommandSequence {
  checksum: string;
  preview: boolean;
  commands: Command[];
}

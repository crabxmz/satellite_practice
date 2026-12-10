import type { Activity, PlanView, Target } from "../api/planTypes";

export const PLAN_START = "2026-12-10T09:00:00Z";

export const TARGETS: Target[] = [
  { id: "ORD-101", name: "Tokyo Bay port", customer: "Maritime", lat: 35.45, lon: 139.82, priority: 1, mode: "spotlight" },
  { id: "ORD-105", name: "Rondônia forest", customer: "NGO", lat: -10.8, lon: -62.9, priority: 3, mode: "stripmap" },
];

export function makeActivity(o: Partial<Activity> = {}): Activity {
  return {
    id: "A-1",
    type: "imaging",
    satelliteId: 99001,
    start: "2026-12-10T10:00:00Z",
    end: "2026-12-10T10:00:30Z",
    targetId: "ORD-101",
    mode: "spotlight",
    ...o,
  };
}

export function makePlan(o: Partial<PlanView> = {}): PlanView {
  return {
    id: "PLN-0001",
    name: "Daily plan",
    revision: 1,
    status: "draft",
    version: 3,
    start: PLAN_START,
    end: "2026-12-11T09:00:00Z",
    activityCount: 2,
    createdBy: "alice",
    createdAt: PLAN_START,
    updatedBy: "alice",
    updatedAt: PLAN_START,
    contributors: ["alice"],
    activities: [
      makeActivity(),
      makeActivity({ id: "A-2", type: "downlink", targetId: undefined, mode: undefined, stationId: "svb", start: "2026-12-10T10:20:00Z", end: "2026-12-10T10:26:00Z" }),
    ],
    validation: {
      errors: 1,
      warnings: 1,
      issues: [
        { severity: "error", code: "no_contact", message: "SAR-DEMO-1 is not visible from Svalbard", activityIds: ["A-2"] },
        { severity: "warning", code: "data_not_downlinked", message: "6.0 GB still on board", activityIds: ["A-1"] },
      ],
      storage: [{ satelliteId: 99001, capacityMB: 64000, points: [{ time: PLAN_START, usedMB: 0 }, { time: "2026-12-10T10:00:30Z", usedMB: 6000 }] }],
    },
    contacts: [
      {
        satelliteId: 99001,
        satelliteName: "SAR-DEMO-1",
        stationId: "svb",
        stationName: "Svalbard",
        aos: "2026-12-10T10:30:00Z",
        tca: "2026-12-10T10:34:00Z",
        los: "2026-12-10T10:38:00Z",
        durationSeconds: 480,
        maxElevationDeg: 40,
      },
    ],
    audit: [{ time: PLAN_START, actor: "alice", action: "created", version: 1 }],
    ...o,
  };
}

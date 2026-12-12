import type { Fault, FaultKind } from "../api/planTypes";

export const FAULT_SCOPE: Record<FaultKind, "station" | "satellite" | "system"> = {
  station_outage: "station",
  uplink_link_loss: "station",
  downlink_degraded: "station",
  partial_uplink: "satellite",
  clock_drift: "satellite",
  ephemeris_error: "satellite",
  control_system_outage: "system",
  payload_fault: "satellite",
  recorder_degraded: "satellite",
  safe_mode: "satellite",
};

/** Short label drawn on the timeline. */
export function faultLabel(f: Fault): string {
  switch (f.kind) {
    case "safe_mode":
      return "SAFE MODE";
    case "payload_fault":
      return "PAYLOAD FAULT";
    case "clock_drift":
      return `CLOCK ${f.magnitude && f.magnitude > 0 ? "+" : ""}${f.magnitude ?? 0}s`;
    case "recorder_degraded":
      return `RECORDER ${Math.round((f.magnitude ?? 0) * 100)}%`;
    case "partial_uplink":
      return `PARTIAL UPLINK ${Math.round((f.magnitude ?? 0) * 100)}% lost`;
    case "ephemeris_error":
      return `ORBIT UPDATE ${f.magnitude && f.magnitude > 0 ? "+" : ""}${f.magnitude ?? 0}s`;
    case "station_outage":
      return "STATION OUTAGE";
    case "uplink_link_loss":
      return "LINK LOSS";
    case "downlink_degraded":
      return `RAIN FADE ${Math.round((f.magnitude ?? 0) * 100)}%`;
    case "control_system_outage":
      return "CONTROL SYSTEM OUTAGE";
  }
}

/** Faults that still matter (not resolved, not ended before `from`). */
export function relevantFaults(faults: Fault[], from: number, to: number): Fault[] {
  return faults.filter((f) => {
    if (f.status === "resolved" && f.resolvedAt && Date.parse(f.resolvedAt) <= Date.parse(f.from)) return false;
    const start = Date.parse(f.from);
    const end = f.end ? Date.parse(f.end) : Infinity;
    return start <= to && end >= from && (f.kind !== "ephemeris_error" || start >= from);
  });
}

/** "10:30–11:30Z", or "from 10:30Z · no end time yet" while open. */
export function faultWindow(f: Fault): string {
  const hhmm = (iso: string) => new Date(iso).toISOString().slice(11, 16);
  return f.end ? `${hhmm(f.from)}–${hhmm(f.end)}Z` : `from ${hhmm(f.from)}Z · no end time yet`;
}

/** Faults that will spoil this activity: same satellite or station, or the
 *  control system for uplinks, during the activity. */
export function faultsAffecting(
  faults: Fault[],
  a: { type: string; satelliteId: number; stationId?: string; start: string; end: string },
): Fault[] {
  const from = Date.parse(a.start);
  const to = Date.parse(a.end);
  return faults.filter((f) => {
    if (f.kind === "ephemeris_error" || !faultOverlaps(f, from, to)) return false;
    switch (FAULT_SCOPE[f.kind]) {
      case "system":
        return a.type === "uplink";
      case "station":
        if (f.stationId !== a.stationId) return false;
        if (f.kind === "uplink_link_loss") return a.type === "uplink";
        if (f.kind === "downlink_degraded") return a.type === "downlink";
        return true;
      default:
        if (f.satelliteId !== a.satelliteId) return false;
        if (f.kind === "payload_fault" || f.kind === "clock_drift") return a.type === "imaging";
        if (f.kind === "partial_uplink") return a.type === "uplink";
        if (f.kind === "recorder_degraded") return a.type !== "uplink";
        return true;
    }
  });
}

/** What a planner can do about a fault in a revision. */
export function reviseHint(f: Fault, a: { type: string }): string {
  const after = f.end ? `move it after ${new Date(f.end).toISOString().slice(11, 16)}Z or ` : "";
  switch (f.kind) {
    case "safe_mode":
      return `Nothing runs on this satellite until it recovers: ${after}re-task the order to another satellite.`;
    case "payload_fault":
      return `The radar is unavailable: ${after}re-task the order to another satellite.`;
    case "clock_drift":
      return "The image would be displaced: wait for the time sync, or accept degraded geolocation.";
    case "recorder_degraded":
      return "Usable capacity is reduced: downlink sooner, or drop lower-priority acquisitions.";
    case "partial_uplink":
      return "Some commands may not load: add a second uplink as backup before the first command.";
    case "control_system_outage":
      return f.end ? `No uplinks can be sent until ${new Date(f.end).toISOString().slice(11, 16)}Z: delete this uplink and use one after it.` : "No uplinks can be sent: delete this uplink; Auto-schedule contacts will pick one later.";
    default:
      return `This ${a.type === "uplink" ? "uplink" : "contact"} won't work at this station: delete it, then Auto-schedule contacts to use another station.`;
  }
}

export function faultOverlaps(f: Fault, from: number, to: number): boolean {
  const start = Date.parse(f.from);
  const end = f.end ? Date.parse(f.end) : Infinity;
  return start < to && end > from;
}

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

export function faultOverlaps(f: Fault, from: number, to: number): boolean {
  const start = Date.parse(f.from);
  const end = f.end ? Date.parse(f.end) : Infinity;
  return start < to && end > from;
}

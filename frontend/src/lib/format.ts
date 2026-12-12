const pad = (n: number) => String(n).padStart(2, "0");

/** "14:05:09" in UTC, as is standard in satellite operations. */
export function utcTime(d: Date | string, withSeconds = true): string {
  const t = typeof d === "string" ? new Date(d) : d;
  const hm = `${pad(t.getUTCHours())}:${pad(t.getUTCMinutes())}`;
  return withSeconds ? `${hm}:${pad(t.getUTCSeconds())}` : hm;
}

/** "Sat Dec 12" (UTC calendar date) */
export function utcDate(d: Date | string): string {
  const t = typeof d === "string" ? new Date(d) : d;
  const wd = t.toLocaleString("en-US", { weekday: "short", timeZone: "UTC" });
  const month = t.toLocaleString("en-US", { month: "short", timeZone: "UTC" });
  return `${wd} ${month} ${t.getUTCDate()}`;
}

/** "Nov 29 14:05Z" */
export function utcDateTime(d: Date | string): string {
  const t = typeof d === "string" ? new Date(d) : d;
  const month = t.toLocaleString("en-US", { month: "short", timeZone: "UTC" });
  return `${month} ${t.getUTCDate()} ${utcTime(t, false)}Z`;
}

/** "9m 30s", "1h 02m", "45s" */
export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h}h ${pad(m)}m`;
  if (m > 0) return `${m}m ${pad(sec)}s`;
  return `${sec}s`;
}

/** Countdown to `target` from `now`: "T-12m 05s", or "in progress" / "ended". */
export function countdown(now: Date, aos: string, los: string): string {
  const a = new Date(aos).getTime();
  const l = new Date(los).getTime();
  const n = now.getTime();
  if (n >= l) return "ended";
  if (n >= a) return "in progress";
  return `T-${formatDuration((a - n) / 1000)}`;
}

export const formatLat = (lat: number) => `${Math.abs(lat).toFixed(2)}°${lat >= 0 ? "N" : "S"}`;
export const formatLon = (lon: number) => `${Math.abs(lon).toFixed(2)}°${lon >= 0 ? "E" : "W"}`;

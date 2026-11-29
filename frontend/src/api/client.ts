import type { ApiErrorBody, GroundStation, GroundTrack, PassesResponse, Satellite } from "./types";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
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

async function getJSON<T>(path: string, query?: Query, signal?: AbortSignal): Promise<T> {
  let res: Response;
  try {
    res = await fetch(buildUrl(path, query), { signal, headers: { Accept: "application/json" } });
  } catch (err) {
    if ((err as Error).name === "AbortError") throw err;
    throw new ApiError(0, "network", "Cannot reach the API server");
  }
  if (!res.ok) {
    let code = "http_error";
    let message = `${res.status} ${res.statusText}`;
    try {
      const body = (await res.json()) as ApiErrorBody;
      code = body.error.code;
      message = body.error.message;
    } catch {
      // The body was not our JSON error shape; keep the HTTP status text.
    }
    throw new ApiError(res.status, code, message);
  }
  return (await res.json()) as T;
}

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
};

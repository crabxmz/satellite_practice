// Simulation-aware "now".
//
// The backend can run an accelerated simulation clock (training and demo
// mode). Every screen must agree with the server on what time it is, or
// countdowns, "now" lines and validation would contradict each other. We
// read the server time and speed once, then extrapolate locally:
//   now = serverNow + (localElapsed × speed)
// Without a sync this is simply the browser's clock.

let syncedReal = Date.now();
let syncedSim = syncedReal;
let speed = 1;

export function setClock(serverNowIso: string, serverSpeed: number, receivedAt = Date.now()): void {
  syncedReal = receivedAt;
  syncedSim = Date.parse(serverNowIso);
  speed = serverSpeed > 0 ? serverSpeed : 1;
}

export function simNow(): Date {
  return new Date(syncedSim + (Date.now() - syncedReal) * speed);
}

export const simNowMs = () => simNow().getTime();

export function clockSpeed(): number {
  return speed;
}

/** Fetches the server clock and resynchronises. Errors keep the previous sync. */
export async function syncClock(fetchClock: () => Promise<{ now: string; speed: number }>): Promise<void> {
  const sent = Date.now();
  try {
    const c = await fetchClock();
    // Assume the server read its clock halfway through the round trip.
    const received = Date.now();
    setClock(c.now, c.speed, sent + (received - sent) / 2);
  } catch {
    // Offline: keep extrapolating from the last sync.
  }
}

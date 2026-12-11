import { useCallback, useEffect, useState } from "react";
import { simNowMs } from "../lib/clock";

/** Visible time window of a plan timeline, with zoom and pan helpers. */
export function useTimelineView(plan: { id: string; start: string; end: string } | undefined, defaultHours = 3) {
  const [view, setView] = useState<[Date, Date]>();
  const planKey = plan ? `${plan.id}|${plan.start}|${plan.end}` : "";

  // Reset the window when a different plan is opened: start just before now,
  // or at the plan start if that is later.
  useEffect(() => {
    if (!plan) return setView(undefined);
    const ps = Date.parse(plan.start);
    const pe = Date.parse(plan.end);
    const span = Math.min(defaultHours * 3600_000, pe - ps);
    const s = Math.min(Math.max(ps, simNowMs() - 15 * 60_000), pe - span);
    setView([new Date(s), new Date(s + span)]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [planKey, defaultHours]);

  const clamp = useCallback(
    (start: number, span: number): [Date, Date] => {
      const ps = Date.parse(plan!.start);
      const pe = Date.parse(plan!.end);
      span = Math.min(span, pe - ps);
      const s = Math.min(Math.max(start, ps), pe - span);
      return [new Date(s), new Date(s + span)];
    },
    [plan],
  );

  const setSpan = (hours: number) => view && setView(clamp(view[0].getTime(), hours * 3600_000));
  const pan = (dir: number) => {
    if (!view) return;
    const span = view[1].getTime() - view[0].getTime();
    setView(clamp(view[0].getTime() + (dir * span) / 2, span));
  };
  /** Scrolls so that `t` is visible (a third from the left) if it is off-screen. */
  const reveal = (t: number) =>
    setView((v) => {
      if (!v || (t >= v[0].getTime() && t <= v[1].getTime())) return v;
      const span = v[1].getTime() - v[0].getTime();
      return clamp(t - span / 3, span);
    });
  const spanHours = view ? (view[1].getTime() - view[0].getTime()) / 3600_000 : defaultHours;

  return { view, setView, setSpan, pan, reveal, spanHours };
}

export const SPANS_H = [1, 3, 6, 12, 24];

export function ZoomControls({ spanHours, setSpan, pan }: { spanHours: number; setSpan: (h: number) => void; pan: (d: number) => void }) {
  return (
    <div className="zoom" role="group" aria-label="Timeline zoom">
      <button type="button" className="btn small" onClick={() => pan(-1)} aria-label="Earlier">
        ◀
      </button>
      {SPANS_H.map((h) => (
        <button key={h} type="button" className={`btn small${Math.abs(spanHours - h) < 0.01 ? " on" : ""}`} onClick={() => setSpan(h)}>
          {h}h
        </button>
      ))}
      <button type="button" className="btn small" onClick={() => pan(1)} aria-label="Later">
        ▶
      </button>
    </div>
  );
}

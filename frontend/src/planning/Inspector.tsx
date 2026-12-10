import type { Activity, Command, Issue, Target } from "../api/planTypes";
import type { GroundStation } from "../api/types";
import { formatDuration, utcDateTime, utcTime } from "../lib/format";
import { shiftActivity } from "./rules";

interface Props {
  activity: Activity | undefined;
  satelliteName: (id: number) => string;
  targets: Map<string, Target>;
  stations: Map<string, GroundStation>;
  issues: Issue[];
  commands: Command[];
  editable: boolean;
  onMove: (a: Activity, start: Date, end: Date) => void;
  onDelete: (a: Activity) => void;
}

/** Details of the selected activity: its issues, generated commands and edit controls. */
export function Inspector({ activity: a, satelliteName, targets, stations, issues, commands, editable, onMove, onDelete }: Props) {
  if (!a) {
    return (
      <div className="inspector empty-state">
        <p className="empty">Select an activity on the timeline to inspect it.</p>
        <p className="hint">Drag bars to reschedule. With a bar focused, ← → move it by 10 s (Shift: 60 s).</p>
      </div>
    );
  }
  const mine = issues.filter((i) => i.activityIds.includes(a.id));
  const durationSec = (Date.parse(a.end) - Date.parse(a.start)) / 1000;
  const nudge = (ms: number) => {
    const { start, end } = shiftActivity(a, ms);
    onMove(a, start, end);
  };
  const resize = (deltaSec: number) => onMove(a, new Date(a.start), new Date(Date.parse(a.end) + deltaSec * 1000));

  return (
    <div className="inspector" aria-label="Activity inspector">
      <div className="inspector-head">
        <span className={`type-badge ${a.type}`}>{a.type}</span>
        <code>{a.id}</code>
      </div>
      <dl>
        <dt>Satellite</dt>
        <dd>{satelliteName(a.satelliteId)}</dd>
        {a.type === "imaging" ? (
          <>
            <dt>Order</dt>
            <dd>{targets.get(a.targetId ?? "")?.name ?? a.targetId}</dd>
            <dt>Mode</dt>
            <dd>{a.mode}</dd>
          </>
        ) : (
          <>
            <dt>Station</dt>
            <dd>{stations.get(a.stationId ?? "")?.name ?? a.stationId}</dd>
          </>
        )}
        <dt>Start</dt>
        <dd>{utcDateTime(a.start).replace(/Z$/, "")}:{utcTime(a.start).slice(6)}Z</dd>
        <dt>Duration</dt>
        <dd>{formatDuration(durationSec)}</dd>
      </dl>

      {editable && (
        <div className="inspector-actions" role="group" aria-label="Adjust activity">
          <button type="button" className="btn small" onClick={() => nudge(-10_000)} aria-label="Move 10 seconds earlier">
            −10 s
          </button>
          <button type="button" className="btn small" onClick={() => nudge(10_000)} aria-label="Move 10 seconds later">
            +10 s
          </button>
          <button type="button" className="btn small" onClick={() => resize(-5)} aria-label="Shorten by 5 seconds">
            shorter
          </button>
          <button type="button" className="btn small" onClick={() => resize(5)} aria-label="Lengthen by 5 seconds">
            longer
          </button>
          <button type="button" className="btn small danger" onClick={() => onDelete(a)}>
            Delete
          </button>
        </div>
      )}

      <h3>Issues</h3>
      {mine.length === 0 ? (
        <p className="ok-text">✓ No constraint violations</p>
      ) : (
        <ul className="issue-list compact">
          {mine.map((i, k) => (
            <li key={k} className={i.severity}>
              <span className="sev">{i.severity === "error" ? "✕" : "!"}</span> {i.message}
            </li>
          ))}
        </ul>
      )}

      <h3>Commands ({commands.length})</h3>
      <ol className="cmd-mini">
        {commands.map((c) => (
          <li key={`${c.satelliteId}-${c.seq}`}>
            <code>{utcTime(c.time)}</code> <strong>{c.opcode}</strong>{" "}
            <span className="params">{c.params.map((p) => `${p.key}=${p.value}`).join(" ")}</span>
          </li>
        ))}
      </ol>
    </div>
  );
}

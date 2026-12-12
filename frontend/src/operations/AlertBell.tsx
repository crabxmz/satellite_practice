import { api } from "../api/client";
import { usePolling } from "../hooks/usePolling";

/**
 * Unacknowledged alerts raised by the server's background monitor. They are
 * detected even when nobody has the Operations view open.
 */
export function AlertBell({ onOpen }: { onOpen: () => void }) {
  const alerts = usePolling((s) => api.alerts(s), 5_000);
  const open = (alerts.data ?? []).filter((a) => !a.ackedBy);
  const errors = open.filter((a) => a.severity === "error").length;
  if (!alerts.data) return null;
  return (
    <button
      type="button"
      className={`alert-bell${open.length ? (errors ? " err" : " warn") : ""}`}
      onClick={onOpen}
      title={open.length ? open.slice(0, 5).map((a) => `• ${a.message}`).join("\n") : "No open alerts"}
      aria-label={`${open.length} unacknowledged alerts`}
    >
      🔔 {open.length}
    </button>
  );
}

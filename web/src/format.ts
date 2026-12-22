import type { AccessRequest, PastSession } from "./api";

export const statuses: Record<AccessRequest["status"], { label: string; color: string }> = {
  pending: { label: "Waiting for approval", color: "blue" },
  active: { label: "Active", color: "teal" },
  denied: { label: "Denied", color: "red" },
  removed: { label: "Access removed", color: "red" },
  ended: { label: "Ended", color: "gray" },
  cancelled: { label: "Cancelled", color: "gray" },
  unanswered: { label: "Nobody answered", color: "gray" },
};

export function duration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor(s / 60) % 60;
  if (h) return `${h}h ${m}m`;
  return m ? `${m}m ${s % 60}s` : `${s}s`;
}

/** For example "30 minutes" or "2 hours". */
export function minutes(n: number): string {
  const [amount, unit] = n >= 60 && n % 60 === 0 ? [n / 60, "hour"] : [n, "minute"];
  return `${amount} ${unit}${amount === 1 ? "" : "s"}`;
}

export function between(from: string, to: string): number {
  return Date.parse(to) - Date.parse(from);
}

/** The time for today, otherwise the date and time. */
export function when(iso: string): string {
  const d = new Date(iso);
  return d.toDateString() === new Date().toDateString()
    ? d.toLocaleTimeString()
    : d.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
}

const reasons: Record<string, string> = {
  finished: "Finished",
  engineer_disconnected: "Engineer disconnected",
  access_expired: "Access ran out",
  recording_failed: "Recording failed",
  device_refused: "Device refused the session",
  operator_ended: "Ended by an operator",
  access_removed: "Access removed",
  key_replaced: "SSH key was replaced",
  signed_out: "Web sign-in ended",
  gateway_stopped: "Gateway was stopped",
  gateway_cut_off: "Gateway stopped unexpectedly",
};

export function whyEnded(s: PastSession): string {
  if (s.reason === "access_removed" && s.ended_by) return `Access removed by ${s.ended_by}`;
  return s.ended_by ? `Ended by ${s.ended_by}` : (reasons[s.reason] ?? s.reason);
}

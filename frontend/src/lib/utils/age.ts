/**
 * "5d" for a past timestamp. A future one reads "0s" (a creation time ahead of
 * the clock is skew) unless `future` is set, then "in 30d" (PLUGIN_UI.md 4.3.3);
 * less than a minute ahead still reads "0s", as skew between the machine and
 * the cluster looks the same.
 */
const SKEW_SECONDS = 60;

export function formatAge(timestamp: string, now = Date.now(), future = false): string {
  if (!timestamp) {
    return "";
  }
  const created = new Date(timestamp);
  if (Number.isNaN(created.getTime())) {
    return timestamp;
  }

  const seconds = Math.floor((now - created.getTime()) / 1000);
  if (seconds < 0) {
    const ahead = Math.ceil((created.getTime() - now) / 1000);
    return future && ahead >= SKEW_SECONDS ? `in ${span(ahead)}` : "0s";
  }
  return span(seconds);
}

function span(seconds: number): string {
  if (seconds < 60) {
    return `${seconds}s`;
  }
  if (seconds < 3600) {
    return `${Math.floor(seconds / 60)}m`;
  }
  if (seconds < 86_400) {
    return `${Math.floor(seconds / 3600)}h`;
  }
  return `${Math.floor(seconds / 86_400)}d`;
}

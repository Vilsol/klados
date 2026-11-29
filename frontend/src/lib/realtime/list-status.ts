// What a list tells the user about the data it shows (section 7.6): one phase
// from the Session's connection, the view's SubError and its ViewStatus.

import {ErrorCode, type SubError, SourceState, type ViewStatus} from "../../gen/klados/v1/realtime_pb";
import type {ConnectionState} from "./client";

export type ListPhase =
  | "connecting"
  | "reconnecting"
  | "syncing"
  | "computing"
  | "live"
  | "relisting"
  | "partial"
  | "polling"
  | "forbidden"
  | "unsupported"
  | "disconnected"
  | "too-large"
  | "error"
  | "invalid-query"
  | "failed";

export interface ListStatus {
  phase: ListPhase;
  label: string;
  /** Detail for the chip's tooltip or the empty state. */
  message: string;
  /** Rows on screen may not be the cluster's current state. */
  stale: boolean;
  /** The view can show no rows until something changes (permissions, budget, query). */
  blocking: boolean;
  /** Share of the load done, 0 to 1, when the server knows how many objects the load brings. */
  progress?: number;
}

const COMPUTING = /^computing (\d+) rows?$/;

/**
 * SYNCING carries "computing N rows" while derived cells (a new CEL filter)
 * are built; that is not a cluster sync and is told apart by the message.
 */
export function computingRows(status: ViewStatus | undefined): number | undefined {
  if (status?.state !== SourceState.SYNCING) {
    return ;
  }
  const m = COMPUTING.exec(status.message);
  return m ? Number(m[1]) : undefined;
}

export function listStatus(
  connection: ConnectionState,
  status: ViewStatus | undefined,
  error: SubError | undefined,
  hasRows: boolean,
): ListStatus {
  if (error) {
    const message =
      error.code === ErrorCode.UNIMPLEMENTED ? "This server does not serve lists over the realtime engine yet" : error.message || "The list failed";
    return {phase: "failed", label: "Failed", message, stale: true, blocking: true};
  }
  if (connection === "failed") {
    return {phase: "failed", label: "Disconnected", message: "The connection to the server was refused; reopen the window", stale: true, blocking: true};
  }
  if (connection === "closed") {
    return {phase: "failed", label: "Closed", message: "", stale: true, blocking: true};
  }
  if (connection === "reconnecting" || (connection === "connecting" && hasRows)) {
    return {phase: "reconnecting", label: "Reconnecting…", message: "Showing the last known rows until the connection is back", stale: true, blocking: false};
  }
  if (connection === "connecting" || !status) {
    return {phase: "connecting", label: "Connecting…", message: "", stale: false, blocking: false};
  }
  const m = status.message;
  switch (status.state) {
    case SourceState.SYNCING: {
      const computing = computingRows(status);
      if (computing !== undefined) {
        return {phase: "computing", label: `Computing ${computing.toLocaleString()} rows…`, message: "Evaluating the filter for every object", stale: false, blocking: false};
      }
      // An older server sends only synced; expected 0 means the size is not known.
      const loaded = status.loaded || status.synced;
      if (status.expected > 0) {
        const done = Math.min(loaded, status.expected);
        return {
          phase: "syncing",
          label: `Syncing ${done.toLocaleString()} of ${status.expected.toLocaleString()}`,
          message: m || `${done.toLocaleString()} of ${status.expected.toLocaleString()} objects loaded`,
          stale: false,
          blocking: false,
          progress: done / status.expected,
        };
      }
      const label = loaded > 0 ? `Syncing ${loaded.toLocaleString()} objects…` : "Syncing…";
      return {phase: "syncing", label, message: m, stale: false, blocking: false};
    }
    case SourceState.LIVE:
      return {phase: "live", label: "Live", message: m, stale: false, blocking: false};
    case SourceState.RELISTING:
      return {phase: "relisting", label: "Relisting…", message: m || "Re-reading the list from the cluster", stale: true, blocking: false};
    case SourceState.PARTIAL:
      return {phase: "partial", label: "Partial", message: m, stale: false, blocking: false};
    case SourceState.POLLING:
      return {phase: "polling", label: "Polling", message: m || "This API cannot be watched; it is re-listed periodically", stale: false, blocking: false};
    case SourceState.FORBIDDEN:
      return {phase: "forbidden", label: "Forbidden", message: m || "You are not allowed to list these objects", stale: true, blocking: true};
    case SourceState.UNSUPPORTED:
      return {phase: "unsupported", label: "Unsupported", message: m || "The cluster does not serve this kind", stale: true, blocking: true};
    case SourceState.DISCONNECTED:
      return {phase: "disconnected", label: "Cluster disconnected", message: m || "Showing the last known rows", stale: true, blocking: false};
    case SourceState.TOO_LARGE:
      return {phase: "too-large", label: "Too large", message: m || "Too large to cache; narrow the namespace selection", stale: true, blocking: true};
    case SourceState.ERROR:
      return {phase: "error", label: "Error", message: m || "The cluster returned an error; retrying", stale: true, blocking: false};
    case SourceState.INVALID_QUERY:
      return {phase: "invalid-query", label: "Invalid query", message: m, stale: false, blocking: true};
    default:
      return {phase: "connecting", label: "Connecting…", message: m, stale: false, blocking: false};
  }
}

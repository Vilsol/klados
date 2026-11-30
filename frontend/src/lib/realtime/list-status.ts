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
  /** What the chip says about details (load plans, Welcome feature "load_details"); undefined when none are missing. */
  details?: DetailsKind;
}

/**
 * Details of a metadata-first load (section 22.9): loading, waiting for
 * demand ("Load details"), or not arriving because their lists fail.
 */
export type DetailsKind = "loading" | "on-demand" | "trouble";

export interface DetailsStatus {
  kind: DetailsKind;
  label: string;
  message: string;
  progress?: number;
}

const DETAILS_TROUBLE: Partial<Record<SourceState, [string, string]>> = {
  [SourceState.ERROR]: ["Details failing", "The cluster returned an error while loading details; retrying"],
  [SourceState.FORBIDDEN]: ["Details forbidden", "You are not allowed to read these objects in full"],
  [SourceState.DISCONNECTED]: ["Details paused", "The cluster is disconnected; details load when it is back"],
  [SourceState.TOO_LARGE]: ["Details too large", "The objects are too large to cache in full"],
};

/** The details part of status; undefined when every row has its details. */
export function detailsStatus(status: ViewStatus | undefined): DetailsStatus | undefined {
  if (!status) {
    return ;
  }
  const {detailsPending: pending, detailsLoaded: loaded, detailsState: state} = status;
  if (state !== SourceState.UNSPECIFIED && state !== SourceState.SYNCING) {
    const [label, fallback] = DETAILS_TROUBLE[state] ?? ["Details not loading", "The lists that bring the details do not load"];
    return {kind: "trouble", label, message: status.detailsMessage || fallback};
  }
  if (pending === 0) {
    return ;
  }
  if (status.detailsOnDemand) {
    return {kind: "on-demand", label: "Details not loaded", message: "Columns that need the whole object load on demand: Load details, or sort or filter by such a column"};
  }
  const total = loaded + pending;
  return {
    kind: "loading",
    label: `Loading details ${loaded.toLocaleString()} of ${total.toLocaleString()}`,
    message: "Rows are complete; the columns that need the whole object are filling in",
    progress: loaded / total,
  };
}

const COMPUTING = /^computing (\d+) rows?$/;
const FILTER_WAITS = /^Filter waits for details: (\d+) of (\d+)$/;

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

const ROWS_COMPLETE = new Set<ListPhase>(["live", "partial", "polling"]);

/**
 * The list's status. loadDetails: the server has the "load_details" feature,
 * so the chip also tells how the details of a metadata-first load fare once
 * the rows are complete, and a CEL filter waiting for them.
 */
export function listStatus(
  connection: ConnectionState,
  status: ViewStatus | undefined,
  error: SubError | undefined,
  hasRows: boolean,
  loadDetails = false,
): ListStatus {
  const base = rowsStatus(connection, status, error, hasRows);
  if (!loadDetails || !status) {
    return base;
  }
  if (base.phase === "syncing") {
    const m = FILTER_WAITS.exec(status.message);
    if (m) {
      const done = Number(m[1]);
      const total = Number(m[2]);
      return {
        phase: "computing",
        label: `Filter waits for details ${done.toLocaleString()} of ${total.toLocaleString()}`,
        message: "The filter reads columns that load with the details; matching rows appear as they arrive",
        stale: false,
        blocking: false,
        progress: total > 0 ? done / total : undefined,
        details: "loading",
      };
    }
    return base;
  }
  const details = ROWS_COMPLETE.has(base.phase) ? detailsStatus(status) : undefined;
  if (!details) {
    return base;
  }
  return {
    ...base,
    label: base.phase === "live" ? details.label : `${base.label} · ${details.label}`,
    message: [details.message, base.message].filter(Boolean).join(". "),
    progress: details.progress,
    details: details.kind,
  };
}

function rowsStatus(connection: ConnectionState, status: ViewStatus | undefined, error: SubError | undefined, hasRows: boolean): ListStatus {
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

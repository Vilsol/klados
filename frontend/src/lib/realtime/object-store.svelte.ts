// ObjectStore: one live object over the Session (docs/REALTIME_REDESIGN.md,
// section 9: drawer, detail page, terminal). The watch follows the name, so a
// deleted and recreated object shows up again under its new UID.

import {type Cell, ErrorCode, ObjectFidelity, type ObjectState, SourceState, type SubError} from "../../gen/klados/v1/realtime_pb";
import {markCached} from "./cache-marks";
import type {ConnectionState, RealtimeClient, WatchHandle} from "./client";

export type K8sObject = Record<string, unknown> & {
  kind?: string;
  metadata?: {name?: string; namespace?: string; uid?: string; [k: string]: unknown};
};

export interface ObjectTarget {
  context: string;
  gvr: string;
  /** Empty for cluster-scoped kinds. */
  namespace: string;
  name: string;
  /** Overview, action and other cell ids to evaluate on the server. */
  cellIds?: string[];
  /** Cells only, no object bytes (the terminal needs the pod, the drawer needs both). */
  cellsOnly?: boolean;
}

export type ObjectPhase =
  | "connecting"
  | "reconnecting"
  | "syncing"
  | "live"
  | "deleted"
  | "missing"
  | "forbidden"
  | "unsupported"
  | "disconnected"
  | "error"
  | "failed";

export interface ObjectStatus {
  phase: ObjectPhase;
  message: string;
  /** What is shown may not be the cluster's current state. */
  stale: boolean;
}

export interface ObjectStoreOptions {
  client: RealtimeClient;
  /**
   * Reads the object when the serving Store keeps no bytes (rows-only mode).
   * Called again whenever the Record version changes.
   */
  fallback?: (target: ObjectTarget) => Promise<K8sObject | undefined>;
}

const decoder = new TextDecoder();

function sameTarget(a: ObjectTarget | undefined, b: ObjectTarget): boolean {
  return (
    !!a &&
    a.context === b.context &&
    a.gvr === b.gvr &&
    a.namespace === b.namespace &&
    a.name === b.name &&
    !!a.cellsOnly === !!b.cellsOnly &&
    JSON.stringify(a.cellIds ?? []) === JSON.stringify(b.cellIds ?? [])
  );
}

export class ObjectStore {
  connection = $state<ConnectionState>("connecting");
  /** The latest ObjectState of the current target; undefined until the first arrives on this Session. */
  state = $state.raw<ObjectState | undefined>(undefined);
  /**
   * The last object seen for the current target; kept while syncing, reconnecting and after a delete. Never a metadata-only object.
   * From the cache it is stripped and marked (cache-marks.ts): show and edit YAML from GetResource, never from this.
   */
  object = $state.raw<K8sObject | undefined>(undefined);
  /**
   * The latest metadata-only object (load plans, section 22.8) while the
   * whole one is on its way; undefined once a full one arrives.
   */
  metadataObject = $state.raw<K8sObject | undefined>(undefined);
  /** The server refused or closed the watch. */
  error = $state.raw<SubError | undefined>(undefined);
  /** The object existed at some point since open: tells "deleted" from "never found". */
  seen = $state(false);

  readonly #client: RealtimeClient;
  readonly #fallback: ObjectStoreOptions["fallback"];
  #handle: WatchHandle | undefined;
  #target: ObjectTarget | undefined;
  #cellIndex = new Map<string, number>();
  #objectVersion = 0n;
  #fallbackSeq = 0;
  #unsubscribeState: (() => void) | undefined;

  constructor(opts: ObjectStoreOptions) {
    this.#client = opts.client;
    this.#fallback = opts.fallback;
  }

  get target(): ObjectTarget | undefined {
    return this.#target;
  }

  get exists(): boolean {
    return this.state?.exists ?? false;
  }

  get uid(): string {
    return this.state?.uid || this.object?.metadata?.uid || "";
  }

  /** How much of the object the latest ObjectState held; servers that predate the field send bytes only at full fidelity. */
  get fidelity(): ObjectFidelity {
    const s = this.state;
    if (!s || s.fidelity !== ObjectFidelity.UNSPECIFIED) {
      return s?.fidelity ?? ObjectFidelity.UNSPECIFIED;
    }
    return s.objectJson.length > 0 ? ObjectFidelity.FULL : ObjectFidelity.UNSPECIFIED;
  }

  /** Top-level fields whose values the cache blanked in the object (Secret data); read them with GetResource. */
  get redactedFields(): string[] {
    return this.state?.redactedFields ?? [];
  }

  get status(): ObjectStatus {
    return objectStatus(this.connection, this.state, this.error, this.seen);
  }

  /** Gone from the cluster while the watch is live (not merely unknown because of a reconnect). */
  get deleted(): boolean {
    return this.status.phase === "deleted";
  }

  cell(id: string): Cell | undefined {
    const state = this.state;
    const i = this.#cellIndex.get(id);
    return state && i !== undefined ? state.cells[i] : undefined;
  }

  open(target: ObjectTarget): void {
    if (this.#handle && sameTarget(this.#target, target)) {
      return;
    }
    const renamed =
      !this.#target ||
      this.#target.context !== target.context ||
      this.#target.gvr !== target.gvr ||
      this.#target.namespace !== target.namespace ||
      this.#target.name !== target.name;
    this.#handle?.close();
    this.#fallbackSeq++;
    if (!this.#unsubscribeState) {
      this.connection = this.#client.state;
      this.#unsubscribeState = this.#client.onState((s) => {
        this.connection = s;
      });
    }
    this.#target = target;
    this.#cellIndex = new Map((target.cellIds ?? []).map((id, i) => [id, i]));
    this.state = undefined;
    this.error = undefined;
    if (renamed) {
      this.object = undefined;
      this.metadataObject = undefined;
      this.seen = false;
      this.#objectVersion = 0n;
    }
    this.#handle = this.#client.watchObject(
      {
        context: target.context,
        gvr: target.gvr,
        namespace: target.namespace,
        name: target.name,
        includeObject: !target.cellsOnly,
        cellIds: target.cellIds ?? [],
      },
      {
        reset: () => {
          this.state = undefined;
        },
        state: (s) => this.#apply(s),
        error: (e) => {
          this.#handle = undefined;
          this.error = e;
        },
      },
    );
  }

  close(): void {
    this.#handle?.close();
    this.#handle = undefined;
    this.#fallbackSeq++;
    this.#unsubscribeState?.();
    this.#unsubscribeState = undefined;
  }

  #apply(s: ObjectState): void {
    this.state = s;
    if (!s.exists) {
      return;
    }
    this.seen = true;
    if (s.version === this.#objectVersion && this.object?.metadata?.uid === s.uid) {
      return;
    }
    if (s.objectJson.length > 0) {
      try {
        const obj = markCached(JSON.parse(decoder.decode(s.objectJson)) as K8sObject);
        this.#objectVersion = s.version;
        if (s.fidelity === ObjectFidelity.METADATA) {
          this.metadataObject = obj;
          return;
        }
        this.object = obj;
        this.metadataObject = undefined;
      } catch (err) {
        // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
        console.error("realtime: object watch sent bytes that do not parse", err);
      }
      return;
    }
    const target = this.#target;
    if (s.objectUnavailable && target && !target.cellsOnly && this.#fallback) {
      this.#objectVersion = s.version;
      const seq = ++this.#fallbackSeq;
      this.#fallback(target).then(
        (obj) => {
          if (seq === this.#fallbackSeq && obj) {
            this.object = obj;
          }
        },
        () => undefined,
      );
    }
  }
}

export function objectStatus(
  connection: ConnectionState,
  state: ObjectState | undefined,
  error: SubError | undefined,
  seen: boolean,
): ObjectStatus {
  if (error) {
    const message =
      error.code === ErrorCode.UNIMPLEMENTED ? "This server does not serve object watches over the realtime engine yet" : error.message || "The watch failed";
    return {phase: "failed", message, stale: true};
  }
  if (connection === "failed" || connection === "closed") {
    return {phase: "failed", message: "The connection to the server was refused; reopen the window", stale: true};
  }
  if (connection === "reconnecting" || (connection === "connecting" && seen)) {
    return {phase: "reconnecting", message: "Showing the last known state until the connection is back", stale: true};
  }
  if (connection === "connecting" || !state) {
    return {phase: "connecting", message: "", stale: false};
  }
  const m = state.message;
  switch (state.state) {
    case SourceState.FORBIDDEN:
      return {phase: "forbidden", message: m || "You are not allowed to read this object", stale: true};
    case SourceState.UNSUPPORTED:
      return {phase: "unsupported", message: m || "The cluster does not serve this kind", stale: true};
    case SourceState.DISCONNECTED:
      return {phase: "disconnected", message: m || "The cluster is disconnected; showing the last known state", stale: true};
    case SourceState.ERROR:
      return {phase: "error", message: m || "The cluster returned an error; retrying", stale: true};
    case SourceState.SYNCING:
      // From a list whose first load still runs: the object is current, its changes follow once the load completes.
      if (state.exists) {
        return {phase: "live", message: m, stale: false};
      }
      return {phase: "syncing", message: m, stale: seen};
    case SourceState.RELISTING:
    case SourceState.UNSPECIFIED:
      return {phase: "syncing", message: m, stale: seen};
    default:
      if (state.exists) {
        return {phase: "live", message: m, stale: false};
      }
      return seen ? {phase: "deleted", message: "This object no longer exists in the cluster", stale: true} : {phase: "missing", message: "Not found", stale: false};
  }
}

export function fidelityName(f: ObjectFidelity): "full" | "metadata" | "none" {
  if (f === ObjectFidelity.FULL) {
    return "full";
  }
  return f === ObjectFidelity.METADATA ? "metadata" : "none";
}

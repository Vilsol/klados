// Object watches and FetchObjects for FakeServer tests, answered by the
// ObjectState and ObjectsPage rules of realtime.proto.

import type {MessageInitShape} from "@bufbuild/protobuf";
import {type CellSchema, ObjectFidelity, SourceState} from "../../../gen/klados/v1/realtime_pb";
import type {FakeSession} from "./fake";
import type {ScriptedView} from "./scripted-view";

const encoder = new TextEncoder();

export type Obj = Record<string, unknown> & {metadata: {uid: string; name: string; namespace?: string; [k: string]: unknown}};

export function bytes(obj: unknown): Uint8Array {
  return encoder.encode(JSON.stringify(obj));
}

export interface ObjectStateInit {
  object?: Obj;
  version?: bigint;
  state?: SourceState;
  message?: string;
  cells?: MessageInitShape<typeof CellSchema>[];
  /** Exists but the Store keeps no bytes. */
  rowsOnly?: boolean;
  /** Left unset, as servers that predate the field do. */
  fidelity?: ObjectFidelity;
  redactedFields?: string[];
}

/** Sends the ObjectState of watch watchId: the object when given, else "does not exist". */
export function sendObject(session: FakeSession, watchId: number, s: ObjectStateInit): void {
  const obj = s.object;
  session.send({
    case: "objectState",
    value: {
      watchId,
      exists: !!obj,
      uid: obj?.metadata.uid ?? "",
      resourceVersion: String(s.version ?? 1n),
      version: s.version ?? 1n,
      objectJson: obj && !s.rowsOnly ? bytes(obj) : new Uint8Array(),
      objectUnavailable: !!s.rowsOnly,
      cells: s.cells ?? [],
      state: s.state ?? SourceState.LIVE,
      message: s.message ?? "",
      fidelity: s.fidelity ?? ObjectFidelity.UNSPECIFIED,
      redactedFields: s.redactedFields ?? [],
    },
  });
}

/**
 * Answers every FetchObjects for view received since the last call, from
 * objects by uid (missing uids come back unavailable). Returns how many it answered.
 */
export class FetchResponder {
  private processed = 0;

  constructor(
    private readonly session: FakeSession,
    private readonly view: ScriptedView,
  ) {}

  answer(objects: ReadonlyMap<string, {obj: Obj; version: bigint; fidelity?: ObjectFidelity}>): number {
    const fresh = this.session.of("fetchObjects").slice(this.processed);
    this.processed += fresh.length;
    for (const req of fresh) {
      if (req.viewId !== this.view.viewId) {
        continue;
      }
      this.session.send({
        case: "objectsPage",
        value: {
          requestId: req.requestId,
          last: true,
          objects: req.rowIds.map((rowId) => {
            const uid = this.view.uidOf(rowId) ?? "";
            const found = objects.get(uid);
            return found
              ? {rowId, uid, version: found.version, resourceVersion: String(found.version), objectJson: bytes(found.obj), fidelity: found.fidelity}
              : {rowId, uid, unavailable: true};
          }),
        },
      });
    }
    return fresh.length;
  }
}

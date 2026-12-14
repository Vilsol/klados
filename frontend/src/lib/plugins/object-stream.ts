// Object streams for frontend plugins (ctx.k8s.watch): an initial snapshot,
// then changes, over the window's realtime Session (WatchObjects). The server
// checks the plugin's permission and caps the objects a watch may hold
// (plugin.ObjectStreamLimit).

import {getLogger} from "$lib/logger";
import type {RealtimeClient} from "$lib/realtime/client";
import {realtimeClient} from "$lib/realtime/index";
import {type ObjectEvent, ObjectEvent_Type, ObjectFidelity} from "../../gen/klados/v1/realtime_pb";

const log = getLogger("plugins");

export type ObjectStreamEventType = "SNAPSHOT_BEGIN" | "ADDED" | "MODIFIED" | "DELETED" | "SNAPSHOT_END";

export interface ObjectStreamEvent {
  type: ObjectStreamEventType;
  object?: unknown;
  /** The object is metadata only (a metadata-first load); the whole one follows as MODIFIED. Absent for whole objects. */
  partial?: boolean;
}

export interface ObjectStreamParams {
  context: string;
  gvr: string;
  namespace: string;
  plugin: string;
}

export interface ObjectStreamTransport {
  watch(params: ObjectStreamParams, onEvent: (event: ObjectStreamEvent) => void, onError: (err: Error) => void): () => void;
}

const EVENT_TYPES: Partial<Record<ObjectEvent_Type, ObjectStreamEventType>> = {
  [ObjectEvent_Type.ADDED]: "ADDED",
  [ObjectEvent_Type.MODIFIED]: "MODIFIED",
  [ObjectEvent_Type.DELETED]: "DELETED",
};

function streamEvent(e: ObjectEvent): ObjectStreamEvent | undefined {
  const type = EVENT_TYPES[e.type];
  if (!type) {
    return ;
  }
  const stub = {metadata: {uid: e.uid, name: e.name, namespace: e.namespace}};
  if (type === "DELETED" || e.objectJson.length === 0) {
    return {type, object: stub};
  }
  let object: unknown;
  try {
    object = JSON.parse(new TextDecoder().decode(e.objectJson));
  } catch {
    object = stub;
  }
  // Older servers leave fidelity unset and send only whole objects.
  return e.fidelity === ObjectFidelity.METADATA ? {type, object, partial: true} : {type, object};
}

/**
 * Plugin watches over the realtime Session (WatchObjects, Welcome feature
 * "object_stream"); events of metadata-only objects carry partial (feature
 * "load_details", ObjectEvent.fidelity). A new Session replays the snapshot,
 * announced by another SNAPSHOT_BEGIN.
 */
export function realtimeObjectStream(client: RealtimeClient): ObjectStreamTransport {
  return {
    watch({context, gvr, namespace, plugin}, onEvent, onError) {
      let begun = false;
      const handle = client.watchObjects(
        {context, gvr, namespace, plugin},
        {
          reset: () => {
            begun = false;
          },
          events: (msg) => {
            if (!begun) {
              begun = true;
              onEvent({type: "SNAPSHOT_BEGIN"});
            }
            for (const e of msg.events) {
              const event = streamEvent(e);
              if (event) {
                onEvent(event);
              }
            }
            if (msg.snapshotEnd) {
              onEvent({type: "SNAPSHOT_END"});
            }
          },
          error: (err) => onError(new Error(err.message || `watching ${gvr} failed`)),
        },
      );
      return () => handle.close();
    },
  };
}

/**
 * Plugin watches over the window's Session. A watch started before the first
 * Welcome waits for it; a Session without "object_stream" refuses the watch,
 * which reaches the plugin as an error.
 */
export function sessionObjectStream(getClient: () => RealtimeClient): ObjectStreamTransport {
  return {
    watch(params, onEvent, onError) {
      const client = getClient();
      let stop: (() => void) | undefined;
      let off: (() => void) | undefined;
      let closed = false;
      const begin = () => {
        if (!closed) {
          stop = realtimeObjectStream(client).watch(params, onEvent, onError);
        }
      };
      if (client.state === "live") {
        begin();
      } else {
        off = client.onState((state) => {
          if (state === "live") {
            off?.();
            // The client re-opens every subscription right after announcing
            // "live", so one added from this listener would be opened twice.
            queueMicrotask(begin);
          } else if (state === "failed" || state === "closed") {
            off?.();
            if (!closed) {
              closed = true;
              onError(new Error(`watching ${params.gvr} failed: the realtime session is unavailable`));
            }
          }
        });
      }
      return () => {
        closed = true;
        off?.();
        stop?.();
      };
    },
  };
}

const sessionTransport = sessionObjectStream(realtimeClient);
let transport: ObjectStreamTransport | null = null;

/** Overrides the transport plugin watches use (tests); null restores the Session's. */
export function setObjectStreamTransport(t: ObjectStreamTransport | null): void {
  transport = t;
}

/** Starts a plugin watch. Exceptions from the plugin's callbacks are logged and never end the stream. */
export function watchObjects(
  params: ObjectStreamParams,
  onEvent: (event: ObjectStreamEvent) => void,
  onError: (err: Error) => void,
): () => void {
  const guard =
    <T>(fn: (arg: T) => void) =>
    (arg: T) => {
      try {
        fn(arg);
      } catch (e) {
        log.error("Plugin watch callback threw", {plugin: params.plugin, gvr: params.gvr, error: String(e)});
      }
    };
  return (transport ?? sessionTransport).watch(params, guard(onEvent), guard(onError));
}

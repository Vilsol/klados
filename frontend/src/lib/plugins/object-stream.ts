// Object streams for frontend plugins (ctx.k8s.watch with the new list engine
// on): an initial snapshot, then changes. They ride the window's realtime
// Session (realtimeObjectStream) when it offers Welcome.features
// "object_stream"; otherwise the fallback builds the same stream from
// ListResourcesWithVersion and the legacy watch:{ctx}:{gvr}:{ns} topic.

import {Events} from "@wailsio/runtime";
import {ListResourcesWithVersion, StartWatch, StopWatch} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {getLogger} from "$lib/logger";
import type {RealtimeClient} from "$lib/realtime/client";
import {realtimeClient} from "$lib/realtime/index";
import {type ObjectEvent, ObjectEvent_Type, ObjectFidelity} from "../../gen/klados/v1/realtime_pb";

const log = getLogger("plugins");

/**
 * How the fallback plugin watch behaves: a watch over more objects than
 * maxObjects fails instead of delivering them. On the Session the server
 * applies the same cap (plugin.ObjectStreamLimit).
 */
export const PLUGIN_WATCH_OPTIONS = {maxObjects: 2000, initialSnapshot: true};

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

const DELTA_TYPES = new Set<string>(["ADDED", "MODIFIED", "DELETED"]);

function uidOf(object: unknown): string | undefined {
  const uid = (object as {metadata?: {uid?: unknown}} | undefined)?.metadata?.uid;
  return typeof uid === "string" && uid ? uid : undefined;
}

function capError(gvr: string, count: number): Error {
  return new Error(`watch over ${gvr} holds ${count} objects, more than the ${PLUGIN_WATCH_OPTIONS.maxObjects} a plugin watch may hold`);
}

export const fallbackObjectStream: ObjectStreamTransport = {
  watch({context, gvr, namespace}, onEvent, onError) {
    const {maxObjects, initialSnapshot} = PLUGIN_WATCH_OPTIONS;
    let closed = false;
    let started = false;
    let live = !initialSnapshot;
    const buffered: ObjectStreamEvent[] = [];
    const uids = new Set<string>();

    const stop = () => {
      if (closed) {
        return;
      }
      closed = true;
      unsub();
      if (started) {
        StopWatch(context, gvr, namespace).catch((e: unknown) => log.warn("StopWatch failed", {gvr, error: String(e)}));
      }
    };
    const fail = (err: Error) => {
      if (!closed) {
        stop();
        onError(err);
      }
    };
    const deliver = (event: ObjectStreamEvent) => {
      if (closed) {
        return;
      }
      const uid = uidOf(event.object);
      if (uid) {
        if (event.type === "DELETED") {
          uids.delete(uid);
        } else {
          uids.add(uid);
        }
      }
      if (uids.size > maxObjects) {
        fail(capError(gvr, uids.size));
        return;
      }
      onEvent(event);
    };
    const startWatch = (resourceVersion: string) => {
      started = true;
      StartWatch(context, gvr, namespace, resourceVersion).catch((e: unknown) => fail(new Error(`watching ${gvr} failed: ${String(e)}`)));
    };

    // Subscribe before listing so changes during the list are kept, then replayed after the snapshot.
    const unsub = Events.On(`watch:${context}:${gvr}:${namespace}`, (wailsEvent: unknown) => {
      const data = (wailsEvent as {data?: {type?: string; object?: unknown}} | undefined)?.data;
      if (closed || !data?.type || !DELTA_TYPES.has(data.type)) {
        return;
      }
      const event = {type: data.type as ObjectStreamEventType, object: data.object};
      if (live) {
        deliver(event);
      } else {
        buffered.push(event);
      }
    });

    if (!initialSnapshot) {
      startWatch("");
      return stop;
    }

    ListResourcesWithVersion(context, gvr, namespace).then(
      ({items, resourceVersion}: {items: unknown[]; resourceVersion: string}) => {
        if (closed) {
          return;
        }
        if (items.length > maxObjects) {
          fail(capError(gvr, items.length));
          return;
        }
        startWatch(resourceVersion ?? "");
        onEvent({type: "SNAPSHOT_BEGIN"});
        for (const object of items) {
          deliver({type: "ADDED", object});
        }
        if (closed) {
          return;
        }
        onEvent({type: "SNAPSHOT_END"});
        live = true;
        for (const event of buffered.splice(0)) {
          deliver(event);
        }
      },
      (e: unknown) => fail(new Error(`listing ${gvr} failed: ${String(e)}`)),
    );
    return stop;
  },
};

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
 * Picks each watch's transport from the window's Session: realtimeObjectStream
 * when the Session offers "object_stream", else the fallback. A watch started
 * before the first Welcome waits for it.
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
          stop = (client.hasFeature("object_stream") ? realtimeObjectStream(client) : fallbackObjectStream).watch(params, onEvent, onError);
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

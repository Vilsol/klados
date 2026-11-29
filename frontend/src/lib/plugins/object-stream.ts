// Object streams for frontend plugins (ctx.k8s.watch): an initial snapshot,
// then changes. The Session message pair for this (behind Welcome.features
// "object_stream") does not exist yet; until a transport for it is registered
// with setObjectStreamTransport, the fallback builds the same stream from
// ListResourcesWithVersion and the legacy watch:{ctx}:{gvr}:{ns} topic.

import {Events} from "@wailsio/runtime";
import {ListResourcesWithVersion, StartWatch, StopWatch} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {getLogger} from "$lib/logger";

const log = getLogger("plugins");

/**
 * How a plugin watch behaves. The cap is an assumption the owner has not
 * confirmed yet: a watch over more objects than this fails instead of
 * delivering them.
 */
export const PLUGIN_WATCH_OPTIONS = {maxObjects: 2000, initialSnapshot: true};

export type ObjectStreamEventType = "SNAPSHOT_BEGIN" | "ADDED" | "MODIFIED" | "DELETED" | "SNAPSHOT_END";

export interface ObjectStreamEvent {
  type: ObjectStreamEventType;
  object?: unknown;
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

let transport: ObjectStreamTransport = fallbackObjectStream;

/** Registers the transport plugin watches use; null restores the fallback. */
export function setObjectStreamTransport(t: ObjectStreamTransport | null): void {
  transport = t ?? fallbackObjectStream;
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
  return transport.watch(params, guard(onEvent), guard(onError));
}

import type {EventItem} from "$lib/event/event-types";
import {eventTimestamp} from "$lib/event/event-columns";
import type {ObjectsQuery} from "../../view-objects.svelte";

export const EVENTS_GVR = "core.v1.events";

/** The events of one object: a field-selected Source on core.v1.events (section 9), shared by the tab and the banner. */
export function involvedObjectEvents(context: string, namespace: string, uid: string): ObjectsQuery {
  return {
    context,
    gvr: EVENTS_GVR,
    namespaces: namespace ? [namespace] : [],
    fieldSelector: `involvedObject.uid=${uid}`,
  };
}

function tsMs(e: EventItem): number {
  const t = Date.parse(eventTimestamp(e));
  return Number.isNaN(t) ? 0 : t;
}

export function newestFirst(events: readonly EventItem[]): EventItem[] {
  return [...events].sort((a, b) => tsMs(b) - tsMs(a));
}

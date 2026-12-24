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

const RANGES = [15, 60, 6 * 60, 24 * 60].map((minutes) => minutes * 60_000);

/** How far back a timeline of these events goes: the shortest range that has them all. */
export function reach(newest: readonly EventItem[], now: number): number {
  const oldest = newest.length > 0 ? tsMs(newest[newest.length - 1]) : now;
  return RANGES.find((r) => now - oldest < r) ?? RANGES[RANGES.length - 1];
}

export function newestFirst(events: readonly EventItem[]): EventItem[] {
  return [...events].sort((a, b) => tsMs(b) - tsMs(a));
}

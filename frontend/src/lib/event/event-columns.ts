import type {EventItem, Severity} from "./event-types";

export function classifySeverity(e: EventItem): Severity {
  return e.type === "Warning" ? "Warning" : "Normal";
}

// When and how often, as enrichers.EventEnricher has it: events of the events.k8s.io API have no
// lastTimestamp and no count.
export function eventTimestamp(e: EventItem): string {
  return e.series?.lastObservedTime || e.lastTimestamp || eventFirstTimestamp(e);
}

export function eventFirstTimestamp(e: EventItem): string {
  return e.firstTimestamp || e.eventTime || e.metadata?.creationTimestamp || "";
}

export function eventCount(e: EventItem): number {
  return e.series?.count || e.count || 1;
}

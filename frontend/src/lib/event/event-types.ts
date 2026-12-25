import type {KubernetesResource} from "$lib/types";

export type Severity = "Warning" | "Normal";

export interface InvolvedObjectRef {
  kind: string;
  apiVersion: string;
  name: string;
  namespace: string;
  uid: string;
}

export interface EventItem {
  metadata?: {name?: string; namespace?: string; uid?: string; creationTimestamp?: string};
  type?: string;
  reason?: string;
  message?: string;
  count?: number;
  firstTimestamp?: string;
  lastTimestamp?: string;
  eventTime?: string;
  involvedObject?: Partial<InvolvedObjectRef>;
  related?: Partial<InvolvedObjectRef>;
  source?: {component?: string; host?: string};
  reportingController?: string;
  reportingComponent?: string;
  series?: {count?: number; lastObservedTime?: string};
  [k: string]: KubernetesResource | undefined;
}

/** An event, or the group of those of a reason about an object, as its row has it. */
export interface SeenEvent {
  severity: Severity;
  reason: string;
  /** Of the object that it is about. */
  kind: string;
  name: string;
  message: string;
  count: number;
  /** Unix times in milliseconds. */
  first?: number;
  last?: number;
  grouped: boolean;
}

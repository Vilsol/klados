// What the server says of the objects of a manifest (internal/services/manifest.go).

export interface FieldConflict {
  field: string;
  manager: string;
  /** The value as it is and as it would be, as JSON; none if it is not set. */
  from?: string;
  to?: string;
  /** They differ, and are not shown. */
  hidden?: boolean;
  /** Only another version of the kind has a field of that name: it cannot be left out. */
  unnamed?: boolean;
}

export interface ApplyResult {
  /** Its place in the text. */
  object: number;
  gvr: string;
  kind: string;
  namespace: string;
  name: string;
  action: string;
  error?: string;
  /** It was sent, and the answer did not come. */
  unsure?: boolean;
  untried?: string;
  /** Fields that others manage and it would change: it was not applied. */
  conflicts?: FieldConflict[];
  ticket?: string;
}

/** With whether that is what became of it, and not what would. */
export type Outcome = ApplyResult & {sent: boolean};

export interface ManifestAnswer {
  object: number;
  ticket?: string;
  left?: string[];
  done?: boolean;
}

export function outcomeText(o: Outcome): string {
  if (o.sent) {
    return o.error || o.action;
  }
  if (o.error) {
    return `would fail: ${o.error}`;
  }
  if (o.conflicts) {
    return "not applied: it would change fields that others manage";
  }
  if (o.untried) {
    return `not tried: ${o.untried}`;
  }
  return o.action === "unchanged" ? "would stay as it is" : `would be ${o.action}`;
}

/** What was applied, in a sentence. */
export function summary(outcomes: Outcome[]): string {
  if (!outcomes.some((o) => o.sent && (o.unsure || !o.error))) {
    return "Nothing was applied.";
  }
  const words = outcomes.map((o) => {
    if (!o.sent) {
      return "not applied";
    }
    if (o.unsure) {
      return "uncertain";
    }
    return o.error ? "failed" : o.action;
  });
  const counts = ["created", "configured", "applied", "unchanged", "failed", "uncertain", "not applied"].map((word) => [words.filter((w) => w === word).length, word] as const);
  return `${counts.filter(([n]) => n > 0).map(([n, word]) => `${n} ${word}`).join(", ")}.`;
}

/**
 * The answers to send next: those from before, and what the user said now of the
 * objects that they were asked about. What was sent is not sent again.
 */
export function answered(before: ManifestAnswer[], outcomes: Outcome[], take: boolean): ManifestAnswer[] {
  return outcomes.map((o) => {
    if (o.sent) {
      return {object: o.object, done: true};
    }
    const was = before.find((a) => a.object === o.object) ?? {object: o.object};
    if (!o.conflicts) {
      return was;
    }
    return take ? {...was, ticket: o.ticket} : {object: o.object, left: [...new Set([...(was.left ?? []), ...o.conflicts.map((c) => c.field)])]};
  });
}

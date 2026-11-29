// Bulk actions over a frozen selection (section 10.5): the keys were resolved
// once, at confirmation, and every request names each object's UID, so the
// server leaves alone an object that was deleted and recreated under the same
// name since (status "replaced"). POST /bulk/{op}, at most 500 targets each.

import type {ObjectKey} from "../../gen/klados/v1/realtime_pb";
import {httpUrl} from "../transport/base";

export type BulkOp = "delete" | "label" | "annotate" | "scale";
export type BulkStatus = "ok" | "replaced" | "gone" | "error";

export interface BulkParams {
  force?: boolean;
  set?: Record<string, string>;
  remove?: string[];
  replicas?: number;
}

export interface BulkResult {
  uid: string;
  namespace: string;
  name: string;
  status: BulkStatus;
  error?: string;
}

export const BULK_CHUNK = 500;
/** Above this many objects the dialog asks for a second confirmation (question 6). */
export const BULK_CONFIRM_THRESHOLD = 5000;

export type Post = (url: string, body: string) => Promise<Response>;

const defaultPost: Post = (url, body) => fetch(url, {method: "POST", headers: {"Content-Type": "application/json"}, body, credentials: "same-origin"});

function isResult(v: unknown): v is BulkResult {
  if (typeof v !== "object" || v === null) {
    return false;
  }
  const r = v as Record<string, unknown>;
  return typeof r.uid === "string" && typeof r.status === "string";
}

/**
 * Runs op over keys in chunks, reporting each chunk's results as they come.
 * A chunk the server refuses as a whole marks its targets "error" and the run
 * goes on with the next.
 */
export async function runBulk(
  op: BulkOp,
  context: string,
  gvr: string,
  keys: readonly ObjectKey[],
  params: BulkParams,
  onResults: (results: BulkResult[]) => void,
  post: Post = defaultPost,
): Promise<BulkResult[]> {
  const all: BulkResult[] = [];
  for (let i = 0; i < keys.length; i += BULK_CHUNK) {
    const targets = keys.slice(i, i + BULK_CHUNK).map((k) => ({uid: k.uid, namespace: k.namespace, name: k.name}));
    let results: BulkResult[];
    try {
      // biome-ignore lint/performance/noAwaitInLoops: chunks run one after another so progress is reported in order
      const res = await post(httpUrl(`/bulk/${op}`), JSON.stringify({context, gvr, targets, ...params}));
      if (!res.ok) {
        throw new Error((await res.text()).trim() || res.statusText);
      }
      const body: unknown = await res.json();
      const list = typeof body === "object" && body !== null ? (body as {results?: unknown}).results : undefined;
      results = Array.isArray(list) ? list.filter(isResult) : [];
    } catch (e) {
      const error = e instanceof Error ? e.message : String(e);
      results = targets.map((t) => ({...t, status: "error" as const, error}));
    }
    all.push(...results);
    onResults(results);
  }
  return all;
}

export function summarize(results: readonly BulkResult[]): Record<BulkStatus, number> {
  const counts: Record<BulkStatus, number> = {ok: 0, replaced: 0, gone: 0, error: 0};
  for (const r of results) {
    counts[r.status] = (counts[r.status] ?? 0) + 1;
  }
  return counts;
}

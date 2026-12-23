import {stringify} from "yaml";
import {LAST_APPLIED_ANNOTATION} from "$lib/kubernetes/metadata";
import {dig} from "./dig";

const MAX = 1 << 20;
const HIDDEN = "(hidden)";

export interface ObjectText {
  /** Undefined when there is nothing at the path. */
  text: string | undefined;
  language: string;
  truncated: boolean;
  /** A Secret's values were left out. */
  hidden: boolean;
}

function blank(values: unknown): unknown {
  return values && typeof values === "object" ? Object.fromEntries(Object.keys(values).map((k) => [k, HIDDEN])) : values;
}

/** An object, or the part of it at path, as the code block shows it (PLUGIN_UI.md 4.4.7). */
export function objectText(obj: Record<string, unknown>, gvr: string, path?: string): ObjectText {
  const {managedFields: _, ...metadata} = (obj.metadata ?? {}) as Record<string, unknown>;
  let shown: Record<string, unknown> = {...obj, metadata};
  const hidden = gvr === "core.v1.secrets";
  if (hidden) {
    // kubectl apply keeps the values in the annotation, too.
    const {[LAST_APPLIED_ANNOTATION]: __, ...annotations} = (metadata.annotations ?? {}) as Record<string, unknown>;
    shown = {...shown, metadata: {...metadata, annotations: metadata.annotations && annotations}, data: blank(obj.data), stringData: blank(obj.stringData)};
  }
  const part = path ? dig(shown, path) : shown;
  if (part === undefined || part === null) {
    return {text: undefined, language: "text", truncated: false, hidden};
  }
  // Not a text, and it is copied as the cluster has it.
  if (gvr === "core.v1.configmaps" && path?.startsWith("binaryData")) {
    return {text: String(part), language: "base64", truncated: false, hidden};
  }
  const text = typeof part === "string" ? part : stringify(part, {sortMapEntries: true, indentSeq: true, lineWidth: 0});
  return {text: text.slice(0, MAX), language: typeof part === "string" ? "text" : "yaml", truncated: text.length > MAX, hidden};
}

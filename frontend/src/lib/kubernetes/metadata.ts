export const LAST_APPLIED_ANNOTATION = "kubectl.kubernetes.io/last-applied-configuration";

const SERVER_META_FIELDS = [
  "resourceVersion",
  "uid",
  "creationTimestamp",
  "generation",
  "selfLink",
  "managedFields",
];

function getMetadata(obj: unknown): Record<string, any> {
  if (!obj || typeof obj !== "object") return {};
  const m = (obj as any).metadata;
  return m && typeof m === "object" ? m : {};
}

export function getLabels(obj: unknown): Record<string, string> {
  const l = getMetadata(obj).labels;
  return l && typeof l === "object" ? { ...l } : {};
}

export function getAnnotations(obj: unknown): Record<string, string> {
  const a = getMetadata(obj).annotations;
  return a && typeof a === "object" ? { ...a } : {};
}

export function getFinalizers(obj: unknown): string[] {
  const f = getMetadata(obj).finalizers;
  return Array.isArray(f) ? [...f] : [];
}

export function stripServerFields(obj: Record<string, any>): Record<string, any> {
  const copy: Record<string, any> = JSON.parse(JSON.stringify(obj ?? {}));
  if (copy.metadata && typeof copy.metadata === "object") {
    for (const f of SERVER_META_FIELDS) delete copy.metadata[f];
  }
  delete copy.status;
  return copy;
}

export function getLastAppliedConfig(obj: unknown): Record<string, any> | null {
  const ann = getAnnotations(obj);
  const raw = ann[LAST_APPLIED_ANNOTATION];
  if (!raw) return null;
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

export interface MetadataMaps {
  labels: Record<string, string>;
  annotations: Record<string, string>;
}

/**
 * A copy of fresh with the label and annotation changes from before to after
 * applied, as a patch would: keys the editor never saw (last-applied, which
 * the realtime cache drops) and keys it left alone keep fresh's values.
 */
export function applyMetadataEdit(fresh: Record<string, any>, before: MetadataMaps, after: MetadataMaps): Record<string, any> {
  const out = JSON.parse(JSON.stringify(fresh));
  out.metadata ??= {};
  for (const field of ["labels", "annotations"] as const) {
    const merged: Record<string, string> = {...(out.metadata[field] ?? {})};
    for (const k of Object.keys(before[field])) {
      if (!(k in after[field])) {
        delete merged[k];
      }
    }
    for (const [k, v] of Object.entries(after[field])) {
      if (before[field][k] !== v) {
        merged[k] = v;
      }
    }
    if (out.metadata[field] || Object.keys(merged).length > 0) {
      out.metadata[field] = merged;
    }
  }
  return out;
}

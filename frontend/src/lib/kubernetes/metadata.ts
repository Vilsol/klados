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

function strings(v: unknown): Record<string, string> {
  const entries = v && typeof v === "object" ? Object.entries(v) : [];
  return Object.fromEntries(entries.map(([k, s]) => [k, typeof s === "string" ? s : JSON.stringify(s)]));
}

export function getLabels(obj: unknown): Record<string, string> {
  return strings(getMetadata(obj).labels);
}

export function getAnnotations(obj: unknown): Record<string, string> {
  return strings(getMetadata(obj).annotations);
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
    const config = JSON.parse(raw);
    return config && typeof config === "object" ? config : null;
  } catch {
    return null;
  }
}

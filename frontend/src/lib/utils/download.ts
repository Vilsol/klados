import {httpUrl} from "$lib/transport/base";
import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

// Desktop webviews do not save anchor downloads, so on desktop (native
// dialogs) the server asks where to save and writes the file itself; in a
// browser the browser downloads as usual.

export interface LogTarget {
  context: string;
  namespace: string;
  pod: string;
  container: string;
  previous: boolean;
  timestamps: boolean;
}

function logQuery(t: LogTarget): string {
  return new URLSearchParams({
    context: t.context,
    namespace: t.namespace,
    pod: t.pod,
    container: t.container,
    previous: String(t.previous),
    timestamps: String(t.timestamps),
  }).toString();
}

function clickDownload(href: string, filename = "") {
  const a = document.createElement("a");
  a.href = href;
  a.download = filename;
  a.click();
}

export function downloadLogs(t: LogTarget) {
  clickDownload(httpUrl(`/download/logs?${logQuery(t)}`));
}

export function downloadText(filename: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], {type: "text/plain"}));
  clickDownload(url, filename);
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

/** Resolves to the saved path, or null when the user cancelled the dialog. */
async function save(path: string, body?: string): Promise<string | null> {
  const res = await fetch(httpUrl(path), {method: "POST", body});
  if (res.status === 204) {
    return null;
  }
  if (!res.ok) {
    throw new Error((await res.text()).trim() || res.statusText);
  }
  return (await res.json()).path;
}

export function saveLogs(t: LogTarget): Promise<string | null> {
  return save(`/save/logs?${logQuery(t)}`);
}

export function saveText(filename: string, text: string): Promise<string | null> {
  return save(`/save/text?${new URLSearchParams({filename})}`, text);
}

export type ExportFormat = "yaml" | "json";

interface SavedExport {
  path: string;
  skipped?: number;
  /** Objects written as metadata only (load plans: Helm release Secrets, details that did not load). */
  partial?: number;
  state?: string;
  /** Why details did not load, when the export is partial ("ERROR", "FORBIDDEN", …). */
  details?: string;
  /** Objects written with blanked values: Secret data/stringData, ConfigMap binaryData. */
  redacted?: number;
}

function redactedNote(queryJson: string, n: number): string {
  const configMaps = (JSON.parse(queryJson) as {gvr?: string}).gvr === "core.v1.configmaps";
  const kind = configMaps ? "ConfigMap" : "Secret";
  return `${configMaps ? "binary values" : "values"} of ${n} ${kind}${n === 1 ? "" : "s"} redacted`;
}

/**
 * Exports every object a realtime view query matches, from the server's
 * cache (the stored objects, without klados-injected fields, Secret and
 * ConfigMap binary values blanked). queryJson is the protojson of a
 * klados.v1.ViewQuery.
 */
export async function exportView(queryJson: string, format: ExportFormat): Promise<void> {
  const params = new URLSearchParams({format, query: queryJson}).toString();
  if (!capabilitiesStore.nativeDialogs) {
    clickDownload(httpUrl(`/download/view?${params}`));
    return;
  }
  try {
    const res = await fetch(httpUrl(`/save/view?${params}`), {method: "POST"});
    if (res.status === 204) {
      return;
    }
    if (!res.ok) {
      throw new Error((await res.text()).trim() || res.statusText);
    }
    const saved = (await res.json()) as SavedExport;
    const notes = [
      saved.redacted ? redactedNote(queryJson, saved.redacted) : "",
      saved.skipped ? `${saved.skipped} skipped` : "",
      saved.partial ? `${saved.partial} metadata only` : "",
      saved.details ? `details ${saved.details.toLowerCase().replaceAll("_", " ")}` : "",
      saved.state ? `list was ${saved.state.toLowerCase()}` : "",
    ].filter(Boolean);
    notificationStore.success(`Saved to ${saved.path}${notes.length > 0 ? ` (${notes.join(", ")})` : ""}`);
  } catch (e) {
    notificationStore.error("Export failed", e instanceof Error ? e.message : String(e));
  }
}

export async function exportText(filename: string, text: string): Promise<void> {
  if (!capabilitiesStore.nativeDialogs) {
    downloadText(filename, text);
    return;
  }
  try {
    const path = await saveText(filename, text);
    if (path) {
      notificationStore.success(`Saved ${filename} to ${path}`);
    }
  } catch (e) {
    notificationStore.error(`Failed to save ${filename}`, e instanceof Error ? e.message : String(e));
  }
}

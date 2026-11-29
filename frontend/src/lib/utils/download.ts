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

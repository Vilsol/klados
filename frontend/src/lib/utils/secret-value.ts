import {copyText} from "@klados/ui";
import {notificationStore} from "$lib/stores/notification.svelte";

// A Secret's data values are base64 of arbitrary bytes. atob() yields one
// char per byte, so treating its result as text mangles anything non-ASCII.

export type SecretValue =
  | {kind: "text"; text: string}
  | {kind: "binary"; bytes: Uint8Array}
  | {kind: "invalid"};

const utf8 = new TextDecoder("utf-8", {fatal: true});

export function decodeSecret(b64: string): SecretValue {
  let raw: string;
  try {
    raw = atob(b64);
  } catch {
    return {kind: "invalid"};
  }
  const bytes = Uint8Array.from(raw, (c) => c.charCodeAt(0));
  try {
    return {kind: "text", text: utf8.decode(bytes)};
  } catch {
    return {kind: "binary", bytes};
  }
}

export function hexPreview(bytes: Uint8Array, max = 16): string {
  const hex = Array.from(bytes.subarray(0, max), (b) => b.toString(16).padStart(2, "0")).join(" ");
  return bytes.length > max ? `${hex} …` : hex;
}

export function describeBinary(bytes: Uint8Array): string {
  return `binary, ${bytes.length} ${bytes.length === 1 ? "byte" : "bytes"}`;
}

/**
 * Copies a value as text, or one that is not text as its base64: the
 * clipboard holds text, and only the encoding carries the bytes exactly.
 * Messages name the key, never the value.
 */
export async function copySecretValue(key: string, b64: string): Promise<boolean> {
  const value = decodeSecret(b64);
  try {
    await copyText(value.kind === "text" ? value.text : b64);
  } catch {
    notificationStore.error(`Could not copy ${key}`, "The clipboard is not available.");
    return false;
  }
  if (value.kind !== "text") {
    notificationStore.success(`Copied ${key} as base64: the value is not text`);
  }
  return true;
}

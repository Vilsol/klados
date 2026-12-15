import {copyText} from "$ui/clipboard";
import {notificationStore} from "$ui/stores/notification.svelte";
import {refTarget} from "./format";
import type {VAction, VRef} from "./model";

/** The command waiting for its confirm dialog; ConfirmHost draws it. */
export const confirming = $state<{action: VAction | null; open: boolean}>({action: null, open: false});

export function openRef(ref: VRef) {
  notificationStore.push(`open ${refTarget(ref)}`);
}

export function runAction(a: VAction) {
  if (a.disabled) {
    return;
  }
  if (a.kind === "command" && a.confirm) {
    confirming.action = a;
    confirming.open = true;
    return;
  }
  perform(a);
}

export function perform(a: VAction) {
  switch (a.kind) {
    case "copy":
      copyText(a.copy ?? "").then(
        () => notificationStore.success("Copied to clipboard", a.copy),
        (e: Error) => notificationStore.error("Copy failed", e.message),
      );
      break;
    case "open":
      if (a.ref) {
        openRef(a.ref);
      }
      break;
    case "command":
      notificationStore.push(`would run command ${a.command}`);
      break;
  }
}

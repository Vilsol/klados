import {mount, unmount} from "svelte";
import ConfirmAction from "./ConfirmAction.svelte";
import type {Asking} from "./runner.svelte";

/** Asks beside every panel, for what outlives the one it came from. */
export function askApart(asking: Asking): Promise<string | undefined> {
  return new Promise((answered) => {
    const dialog = mount(ConfirmAction, {
      target: document.body,
      props: {
        asking,
        onanswer: (typed) => {
          void unmount(dialog);
          answered(typed);
        },
      },
    });
  });
}

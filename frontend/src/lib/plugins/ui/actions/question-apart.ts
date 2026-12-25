import {type ComponentProps, mount, unmount} from "svelte";
import Alone from "$lib/components/Alone.svelte";
import ConfirmAction from "./ConfirmAction.svelte";
import type {Asking} from "./runner.svelte";

/** Asks beside every panel, for what outlives the one it came from. A question that broke and is closed is a no. */
export function askApart(asking: Asking): Promise<string | undefined> {
  return new Promise((answered) => {
    const onanswer = (typed?: string) => {
      void unmount(dialog);
      answered(typed);
    };
    const dialog = mount(Alone<ComponentProps<typeof ConfirmAction>, object>, {
      target: document.body,
      props: {name: "this question", component: ConfirmAction, given: {asking, onanswer}, onclose: () => onanswer()},
    });
  });
}

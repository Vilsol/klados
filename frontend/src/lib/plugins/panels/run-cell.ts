import {type ComponentProps, mount, unmount} from "svelte";
import Alone from "$lib/components/Alone.svelte";
import CellClick from "./CellClick.svelte";

/** Does what a click on a cell of a listColumn does, for the object of its row. */
export function runCell(props: Omit<ComponentProps<typeof CellClick>, "ondone">): void {
  const ondone = () => void unmount(host);
  const host = mount(Alone<ComponentProps<typeof CellClick>, object>, {target: document.body, props: {name: "what you asked for", component: CellClick, given: {...props, ondone}, onclose: ondone}});
}

import {type ComponentProps, mount, unmount} from "svelte";
import CellClick from "./CellClick.svelte";

/** Does what a click on a cell of a listColumn does, for the object of its row. */
export function runCell(props: Omit<ComponentProps<typeof CellClick>, "ondone">): void {
  const host = mount(CellClick, {target: document.body, props: {...props, ondone: () => void unmount(host)}});
}

// The plugin UI renderer. The folders beside blocks/ register what they draw
// with registerBlocks (blocks/registry.ts); import each of them here, so that
// whoever draws a panel gets every block.
import "./actions";

export type {ActionHost, ActionPreview, ActionResult, ActionRow, ActionRun, RowObject} from "./actions/host";
export {default as Panel} from "./blocks/Panel.svelte";
export type {PanelHandlers} from "./blocks/context";
export type {PanelScope} from "./blocks/memory";

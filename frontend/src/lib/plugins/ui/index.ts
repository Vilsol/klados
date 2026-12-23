// The plugin UI renderer. The folders beside blocks/ register what they draw
// with registerBlocks (blocks/registry.ts); import each of them here, so that
// whoever draws a panel gets every block.
import "./actions";
import "./chart";
import "./collections";
import "./graph";
import "./host";
import "./inputs/register";
import "./picture";

export type {ActionAnswer, ActionHost, ActionQuestion, ActionRequest, QuestionFacts, ShownPanel} from "./actions/host";
export {panelActions} from "./actions/panel-host";
export {default as Panel} from "./blocks/Panel.svelte";
export type {OpenForm} from "./inputs/host";
export type {PanelHandlers, PanelPlace, TablePage} from "./blocks/context";
export type {PanelScope} from "./blocks/memory";
export type {FormHandlers, FormSources} from "./inputs/host";
export {panelForms} from "./inputs/panel-host";

import {getContext, setContext} from "svelte";
import type {ActionHost} from "../actions/host";
import type {ActionRunner} from "../actions/runner.svelte";
import type {DialogState} from "../dialog/state.svelte";
import type {FormHandlers} from "../inputs/host";
import type {ValueHandlers} from "../values";
import type {PanelMemory} from "./memory";

/** The rows that a paged table shows: sort is a column's id with "-" before it for descending, "" for the template's order. */
export interface TablePage {
  offset: number;
  count: number;
  sort: string;
  search: string;
  /** Another number asks for the same rows anew: the page has moved on with those it began with. */
  again: number;
}

/** What a panel's blocks report to whoever draws the panel; see ValueHandlers. */
export interface PanelHandlers extends ValueHandlers {
  /**
   * What the user chose in block k, which the host must know: the tab of a tabs block, of which it evaluates only the
   * selected one, or how many entries of a list to show (next).
   */
  onselecttab?: (k: string, id: string) => void;
  /** The open rows of rows table k changed: the host evaluates only their expand blocks. */
  onexpandrows?: (k: string, rows: string[]) => void;
  /** The user asked paged table k for other rows. */
  onpage?: (k: string, page: TablePage) => void;
  /** Runs what needs the server; without it those actions are not drawn. */
  actionHost?: ActionHost;
  /** An action was done that closes the dialog it stands in. */
  onclose?: () => void;
  /** What the forms tell the host (panelForms), and the cluster data their inputs read. */
  forms?: FormHandlers;
  /** The window that the panel's dialog is drawn in. Without it the dialog stands in the page. */
  frame?: DialogFrame;
}

/** What draws the window of a dialog, and outlives its models. */
export interface DialogFrame {
  readonly state: DialogState;
  /** Why nothing can be checked or sent now. */
  readonly blocked?: string;
  /** The user wants to close it. */
  close: () => void;
  /** Its submit was done, and does not want it to stay. */
  done: () => void;
}

/**
 * Where the app opened the panel. Host blocks read this cluster and no other,
 * whatever a model says; without a place they show nothing.
 */
export interface PanelPlace {
  /** Context id. */
  context: string;
  /** The panel's own object; none on a page or in a widget. */
  object?: {gvr: string; namespace?: string; name?: string};
  /** The plugin's permissions, or "app" for klados' own templates. Without them only the panel's own object is shown. */
  access?: "app" | {logs?: boolean; exec?: boolean; resources?: {group: string; version: string; resource: string; verbs: string[]}[]};
}

/** What every block of a panel can read besides its own model. */
export interface PanelContext {
  /** The plugin's name, shown where one of its blocks failed. */
  readonly plugin: string | undefined;
  readonly place: PanelPlace | undefined;
  /** A clock for the values; undefined for the shared one. */
  readonly now: number | undefined;
  /** The handlers; onaction goes through the runner. */
  readonly on: PanelHandlers;
  readonly memory: PanelMemory;
  readonly runner: ActionRunner;
  /** What block k keeps while its component comes and goes, until the panel closes. */
  kept: <T>(k: string, make: () => T) => T;
}

/** Where a block stands: Section and Card set it for what they hold. */
export interface Placement {
  /** The level of the next heading. */
  readonly level: number;
  /** On the surface colour rather than the page's: boxes inside take the other one. */
  readonly raised: boolean;
  /** Inside no section or card. */
  readonly top: boolean;
}

const PANEL = Symbol("plugin-ui-panel");
const PLACEMENT = Symbol("plugin-ui-placement");

export const setPanel = (panel: PanelContext): PanelContext => setContext(PANEL, panel);
export const getPanel = (): PanelContext => getContext<PanelContext>(PANEL);
export const setPlacement = (placement: Placement): Placement => setContext(PLACEMENT, placement);
export const getPlacement = (): Placement => getContext<Placement>(PLACEMENT);

export const headingTag = (level: number): "h1" | "h2" | "h3" | "h4" | "h5" | "h6" => `h${Math.min(6, Math.max(1, level)) as 1 | 2 | 3 | 4 | 5 | 6}`;

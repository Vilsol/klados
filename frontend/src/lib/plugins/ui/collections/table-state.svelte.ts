import {SvelteMap} from "svelte/reactivity";

/** What the user did to a table, kept until the panel closes. */
export class TableState {
  search = $state("");
  /** The first row of a paged table to show. */
  offset = $state(0);
  again = $state(0);
  /** Columns shown or hidden against the template. */
  readonly columns = new SvelteMap<string, boolean>();
  /** Selected row keys, with the row's identity (rowIdentity). */
  readonly selected = new SvelteMap<string, string>();
  /** Rows opened or closed by the user. */
  readonly open = new SvelteMap<string, boolean>();
}

import {SvelteMap} from "svelte/reactivity";

// What the user chose in a panel: open sections, tabs, "show all". Kept
// outside the components, which come and go with a block's state, and for the
// session: sections per template and kind, the rest per template and object
// (PLUGIN_UI.md 4.5.1, 4.5.3).

export interface PanelScope {
  /** Plugin, template and kind. */
  kind: string;
  /** Context, namespace and name; empty without an object. */
  object: string;
}

export const panelKind = (plugin: string, slot: string, template: string, gvr = "") => `${plugin}/${slot}/${template} ${gvr}`;

export interface PanelMemory {
  sectionOpen: (k: string) => boolean | undefined;
  setSectionOpen: (k: string, open: boolean) => void;
  cardOpen: (k: string) => boolean | undefined;
  setCardOpen: (k: string, open: boolean) => void;
  tab: (k: string) => string | undefined;
  setTab: (k: string, id: string) => void;
  /** The tab at which somebody opened the panel (wantTab), until a tabs block that has it takes it. */
  wantedTab: () => string | undefined;
  tookTab: () => void;
  showAll: (k: string) => boolean;
  setShowAll: (k: string, all: boolean) => void;
  /** The order the user gave table k: the column, "-" before it for descending. */
  sort: (k: string) => string | undefined;
  setSort: (k: string, sort: string) => void;
}

type Choices = SvelteMap<string, string | boolean>;

const session: Choices = new SvelteMap();

const want = (kind?: string) => JSON.stringify(["want", kind]);

/** Has the panel of that kind (PanelScope) open the tab id, whatever was chosen there before. */
export const wantTab = (kind: string, id: string) => session.set(want(kind), id);

/** The session's memory for scope; without one, a memory of its own that ends with the panel. */
export function panelMemory(scope?: PanelScope): PanelMemory {
  const choices: Choices = scope ? session : new SvelteMap();
  const kind = (k: string) => JSON.stringify(["section", scope?.kind, k]);
  const object = (what: string, k: string) => JSON.stringify([what, scope?.kind, scope?.object, k]);
  return {
    sectionOpen: (k) => choices.get(kind(k)) as boolean | undefined,
    setSectionOpen: (k, open) => choices.set(kind(k), open),
    cardOpen: (k) => choices.get(object("card", k)) as boolean | undefined,
    setCardOpen: (k, open) => choices.set(object("card", k), open),
    tab: (k) => choices.get(object("tab", k)) as string | undefined,
    setTab: (k, id) => choices.set(object("tab", k), id),
    wantedTab: () => choices.get(want(scope?.kind)) as string | undefined,
    tookTab: () => choices.delete(want(scope?.kind)),
    showAll: (k) => choices.get(object("all", k)) === true,
    setShowAll: (k, all) => choices.set(object("all", k), all),
    sort: (k) => choices.get(object("sort", k)) as string | undefined,
    setSort: (k, sort) => choices.set(object("sort", k), sort),
  };
}

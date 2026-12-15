// Mirror of spikes/pluginui/tmpl/model.go (the resolved view model).

export type Kind = "text" | "badge" | "age" | "progress" | "ref" | "chips";
export type Tone = "neutral" | "ok" | "warn" | "error" | "info";
export type State = "" | "pending" | "error" | "unavailable";
export type Slot =
  | "detailTab"
  | "overviewField"
  | "listColumn"
  | "contextMenu"
  | "headerWidget"
  | "statusBar"
  | "commandOverlay";

export interface View {
  plugin: string;
  slot: Slot;
  id: string;
  label?: string;
  blocks?: VBlock[];
  value?: VValue;
  action?: VAction;
  error?: string;
}

export interface VBlock {
  type: "section" | "fields" | "table" | "text" | "actions";
  title?: string;
  blocks?: VBlock[];
  inline?: boolean;
  fields?: VField[];
  table?: VTable;
  text?: VValue;
  actions?: VAction[];
}

export interface VField {
  label: string;
  value: VValue;
}

export interface VValue {
  kind: Kind;
  text?: string;
  tone?: Tone;
  tooltip?: string;
  time?: string;
  fraction?: number;
  ref?: VRef;
  chips?: VValue[];
  state?: State;
  error?: string;
}

export interface VRef {
  gvr?: string;
  group?: string;
  kind?: string;
  namespace?: string;
  name: string;
}

export interface VTable {
  source: "view" | "rows";
  gvr?: string;
  columns: {label: string; align?: string}[];
  rows: {key: string; cells: VValue[]}[];
  total: number;
  truncated?: boolean;
  title?: string;
  empty?: string;
  footer?: string;
}

export interface VAction {
  id: string;
  label: string;
  kind: "open" | "copy" | "command";
  copy?: string;
  ref?: VRef;
  command?: string;
  mutates?: boolean;
  confirm?: string;
  disabled?: boolean;
  disabledReason?: string;
}

/** One element of `go run ./cmd/resolve`'s output. */
export interface Entry {
  name: string;
  title: string;
  variant?: string;
  now: string;
  view: View;
  diags?: unknown[];
}

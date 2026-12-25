// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface Action {
  t: string;
  k: string;
  state?: string;
  error?: string;
  id: string;
  label: string;
  kind: string;
  intent?: string;
  icon?: string;
  mutates: boolean;
  disabled?: boolean;
  disabledReason?: string;
  readOnly?: boolean;
  confirm?: Confirm;
  asks?: boolean;
  undo?: boolean;
  then?: Action;
  target?: Ref;
  ref?: Ref;
  in?: string;
  navigate?: Navigate;
  text?: string;
  url?: string;
  safe?: boolean;
  filename?: string;
  mime?: string;
  refresh?: string[];
  dialog?: string;
  params?: Record<string, unknown>;
  panel?: string;
  container?: string;
  port?: number;
}

export interface ColumnCell {
  t: string;
  main?: string;
  parts: Record<string, string> | null;
  options: ColumnOptions | null;
}

export interface ColumnMarker {
  label: string;
}

export interface ColumnOptions {
  tone?: string;
  empty: string;
  copy?: boolean;
  mono?: boolean;
  maxLines?: number;
  variant?: string;
  format?: string;
  precision?: number;
  unit?: string;
  base?: string;
  labels?: string[];
  label?: string;
  thresholds?: Threshold[];
  markers?: ColumnMarker[];
  showKind?: boolean;
  text?: string;
  max?: number;
  filterLink?: boolean;
  gvr?: string;
  icon?: string;
  src?: string;
  alt?: string;
  size?: string;
  decode?: string;
  usage?: string;
}

export interface Confirm {
  title: string;
  body?: string;
  confirmLabel?: string;
  typeToConfirm?: string;
  preview?: boolean;
}

export interface EntryTo {
  gvr?: string;
  page?: string;
}

export interface Failure {
  file: string;
  line: number;
  column: number;
  expr: string;
  kind: string;
  count: number;
}

export interface FileStatus {
  file: string;
  slot?: string;
  id?: string;
  loaded: boolean;
  errors: number;
  warnings: number;
}

export interface Health {
  level: string;
  reason?: string;
}

export interface Navigate {
  to: string;
  gvr?: string;
  namespaces?: string[];
  labelSelector?: string;
  search?: string;
  types?: string[];
  page?: string;
  params?: Record<string, unknown>;
  tab?: string;
}

export interface Perform {
  kind: string;
  ref?: Ref;
  in?: string;
  navigate?: Navigate;
  text?: string;
  url?: string;
  refresh?: string[];
  dialog?: string;
  params?: Record<string, unknown>;
  panel?: string;
  target?: Ref;
  container?: string;
  port?: number;
}

export interface Problem {
  file: string;
  line: number;
  column: number;
  path: string;
  message: string;
  fix?: string;
  severity: Severity;
  pass: number;
}

export interface Ref {
  gvr?: string;
  group?: string;
  kind?: string;
  namespace?: string;
  name: string;
  text?: string;
  served?: boolean;
  health?: Health;
}

export interface Set {
  files: FileStatus[] | null;
  problems: Problem[] | null;
  vocabulary: string;
  slots?: Slot[];
}

export const Severity = {
  SeverityError: "error",
  SeverityWarning: "warning",
} as const;
export type Severity = (typeof Severity)[keyof typeof Severity];

export interface Slot {
  slot: string;
  id: string;
  gvr?: string;
  label?: string;
  icon?: string;
  order: number;
  group?: string;
  depends?: boolean;
  keywords?: string[];
  picker?: boolean;
  to?: EntryTo;
  badge?: boolean;
  column?: TableColumn;
}

export interface Success {
  toast?: string;
  refresh?: string[];
  then?: Perform;
  close?: boolean;
  stay?: boolean;
  next?: string;
}

export interface TableColumn {
  id: string;
  label: string;
  align?: string;
  width?: string;
  hidden?: boolean;
  sortable?: boolean;
  cell?: ColumnCell;
  sort?: string;
  onClick?: Action;
}

export interface Threshold {
  at: number;
  tone: string;
}

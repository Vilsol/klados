// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

import type * as ui from "./ui/models";

export interface CommandEntry {
  pluginName: string;
  id: string;
  label: string;
  icon?: string;
  component?: string;
  perms: PermsSummary;
}

export interface ContextMenuEntry {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
}

export interface DetailTabEntry {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
  perms: PermsSummary;
}

export interface Grant {
  text: string;
  level: GrantLevel;
  keys: string[] | null;
  new?: boolean;
  uses?: string[];
  unused?: string[];
}

export const GrantLevel = {
  LevelChange: "change",
  LevelDanger: "danger",
  LevelOther: "other",
  LevelRead: "read",
} as const;
export type GrantLevel = (typeof GrantLevel)[keyof typeof GrantLevel];

export interface HeaderWidgetEntry {
  pluginName: string;
  id: string;
  component: string;
}

export interface ListColumnEntry {
  pluginName: string;
  gvr: string;
  id: string;
  columnId: string;
  label: string;
  component: string;
  expr: string;
  sortExpr?: string;
  inputs?: Record<string, string>;
  needsObject?: boolean;
  width?: number;
}

export interface OverviewFieldEntry {
  pluginName: string;
  gvr: string;
  id: string;
  label: string;
  component: string;
}

export interface PermsSummary {
  resources?: ResourcePerm[];
  logs?: boolean;
  exec?: boolean;
  storage?: boolean;
  events?: boolean;
  wasi?: string[];
}

export interface PluginInfo {
  name: string;
  version: string;
  displayName: string;
  description?: string;
  status: string;
  error?: string;
  conflictWarnings?: string[];
  leavesOut?: string[];
  dir: string;
  permissions?: PermsSummary;
  grants?: Grant[];
  second?: boolean;
  confirmed: boolean;
  development?: boolean;
  components?: number;
  componentsRun?: boolean;
  componentsChanged?: boolean;
  ui?: ui.Set;
  failures?: ui.Failure[];
}

export interface ResourcePerm {
  group: string;
  version: string;
  resource: string;
  verbs: string[] | null;
}

export interface SidebarEntry {
  category: string;
  label: string;
  gvr: string;
  icon?: string;
  plugin: string;
}

export interface StatusBarEntry {
  pluginName: string;
  id: string;
  component: string;
}

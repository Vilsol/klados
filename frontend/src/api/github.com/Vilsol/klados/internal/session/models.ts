// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

import type * as config from "../config/models";

export interface BottomLog {
  clusterContext: string;
  namespace: string;
  pod: string;
}

export interface BottomPanel {
  height: number;
  open: boolean;
}

export interface LegacyContext {
  connected?: boolean;
  lastActive?: boolean;
  activeNamespace?: unknown;
  openTabs?: unknown[];
}

export interface OpenObject {
  gvr: string;
  namespace?: string;
  name: string;
  tab?: string;
  full?: boolean;
}

export interface ParkedChoice {
  into?: string;
  of: string;
}

export interface ParkedState {
  namespace?: boolean;
  tabs?: number;
  connected?: boolean;
}

export interface Snapshot {
  schemaVersion: number;
  connectedClusters: string[] | null;
  lastActiveContext?: string;
  activeNamespaces: Record<string, string> | null;
  selectedNamespaces?: Record<string, string[] | null>;
  settings?: Record<string, Record<string, unknown> | null>;
  columns?: Record<string, Record<string, config.GVRColumnPrefs | null> | null>;
  compactRows?: Record<string, boolean>;
  favoriteNamespaces?: Record<string, string[] | null>;
  theme?: string;
  filters?: Record<string, Record<string, config.SavedFilter[] | null> | null>;
  recentNamespaces?: Record<string, string[] | null>;
  portForwards?: Record<string, config.SavedPortForward[] | null>;
  kubeconfigPaths?: string[];
  favoriteContexts?: string[];
  parkedChoices?: Record<string, ParkedChoice>;
  contextOrder?: string;
  openTabs: TabState[] | null;
  activeTab: number;
  sidebarCollapsed: boolean;
  terminalFontSize: number;
  sidebarWidth?: number;
  window: WindowState;
  sidebarOpen?: Record<string, boolean>;
  favoriteKinds?: string[];
  bottomPanel?: BottomPanel;
  bottomLogs?: BottomLog[];
  legacyContexts?: Record<string, LegacyContext | null>;
  pendingTabs?: TabState[];
}

export interface TabState {
  clusterContext: string;
  gvr: string;
  namespace: string;
  name: string;
  scrollPosition?: number;
  filter?: string;
  object?: OpenObject;
}

export interface WindowState {
  x: number;
  y: number;
  width: number;
  height: number;
  placed?: boolean;
  maximised?: boolean;
}

// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface Action {
  name: string;
  label: string;
  disabledWhen?: string;
  disabledReason?: string;
}

export const AlignType = {
  AlignCenter: "center",
  AlignLeft: "left",
  AlignRight: "right",
} as const;
export type AlignType = (typeof AlignType)[keyof typeof AlignType];

export interface Column {
  id?: string;
  name: string;
  expr: string;
  renderType: RenderType;
  width?: number;
  align?: AlignType;
  hidden?: boolean;
  sortExpr?: string;
  inputs?: Record<string, string>;
}

export interface Descriptor {
  group: string;
  version: string;
  resource: string;
  kind?: string;
  columns: Column[] | null;
  overviewFields?: OverviewField[];
  detailPanels?: string[];
  actions?: Action[];
  without?: string[];
  clusterScoped?: boolean;
  isVirtual?: boolean;
  groupLabel?: string;
  available: boolean;
  loadPlan?: LoadPlanSpec;
  plugin?: string;
  kladosColumns?: boolean;
}

export interface LoadPlanSpec {
  metadataFirst?: string;
  steps?: LoadStepSpec[];
}

export interface LoadStepSpec {
  fieldSelector?: string;
  fidelity?: string;
  cells?: Record<string, unknown>;
}

export interface OverviewField {
  label: string;
  expr: string;
  renderType: RenderType;
  plugin?: string;
}

export const RenderType = {
  RenderAge: "age",
  RenderBadge: "badge",
  RenderContainers: "containers",
  RenderControlledBy: "controlledBy",
  RenderProgress: "progress",
  RenderText: "text",
  RenderUsage: "usage",
} as const;
export type RenderType = (typeof RenderType)[keyof typeof RenderType];

export interface Template {
  gvr: string;
  name: string;
  description: string;
  content: string;
  source: string;
}

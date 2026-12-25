// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

import type * as cluster from "../cluster/models";
import type * as config from "../config/models";
import type * as plugin from "../plugin/models";
import type * as ui from "../plugin/ui/models";
import type * as session from "../session/models";

export interface ActionConfirmation {
  id: string;
  plugin: string;
  cluster: string;
  target?: ui.Ref;
  targetUid?: string;
  effect: ConfirmEffect;
  danger?: boolean;
  preview?: string;
  then?: ConfirmStep[];
  objects?: string[];
  leftOut?: ConfirmLeave[];
  pluginTexts: PluginTexts;
}

export interface ActionPreview {
  outcome: PreviewOutcome;
  why?: string;
  changes?: PreviewChange[];
  more?: number;
  object?: string;
  cut?: boolean;
  of?: string;
  then?: ActionPreview[];
}

export const ActionStatus = {
  ActionCancelled: "cancelled",
  ActionConfirm: "confirm",
  ActionDone: "ok",
  ActionFailed: "error",
  ActionRefused: "refused",
  ActionRunning: "running",
  ActionSent: "sent",
  ActionUncertain: "uncertain",
} as const;
export type ActionStatus = (typeof ActionStatus)[keyof typeof ActionStatus];

export const CapabilityState = {
  CapabilityAvailable: "available",
  CapabilityUnavailable: "unavailable",
  CapabilityUnknown: "unknown",
} as const;
export type CapabilityState = (typeof CapabilityState)[keyof typeof CapabilityState];

export interface ClusterInfo {
  context: cluster.KubeContext;
  serverUrl: string;
  metricsServer: CapabilityState;
  prometheusUrl: string;
  prometheusSource: string;
}

export interface ComponentsQuestion {
  count: number;
  trusted: boolean;
  text: string;
}

export interface ConfirmEffect {
  kind: string;
  text: string;
  count?: number;
  creates?: boolean;
  mode?: string;
  subresource?: string;
  propagation?: string;
  command?: string;
}

export interface ConfirmLeave {
  row: string;
  why: string;
}

export interface ConfirmStep {
  target?: ui.Ref;
  targetUid?: string;
  effect: ConfirmEffect;
}

export interface InstalledPlugin {
  name: string;
  version: string;
  from?: string;
}

export interface KubeconfigIssues {
  errors: cluster.SourceError[] | null;
  parked?: ParkedContext[];
  merged?: MergeSummary[];
  left?: LeftCopy[];
  tlsNotice?: string;
}

export interface LeftCopy {
  path: string;
  contexts?: string[];
}

export interface MergeSummary {
  name: string;
  into?: ParkedTarget;
  fills?: string[];
  drops?: string[];
  gone?: string[];
  writable?: string[];
  text: string;
}

export interface Operation {
  id: string;
  plugin: string;
  title: string;
  label: string;
  context: string;
  cluster: string;
  target?: ui.Ref;
  status: ActionStatus;
  refusal?: RefusalCode;
  started: string;
  ended?: string;
  steps: number;
  fraction?: number;
  message?: string;
  waits?: string;
  whole?: boolean;
  cancelling?: boolean;
  did?: string;
  result?: string;
}

export interface OrphanPodDTO {
  contextName: string;
  namespace: string;
  podName: string;
  pvcName: string;
  createdAt: string;
  sessionUuid: string;
  unsure: boolean;
}

export interface ParkedContext {
  name: string;
  held: boolean;
  readOnly: boolean;
  target?: ParkedTarget;
  targetLoaded?: boolean;
  doubt?: string[];
  contested?: string[];
  reason: string;
  settings: config.ParkedSettings;
  session: session.ParkedState;
  contexts: ParkedTarget[] | null;
}

export interface ParkedTarget {
  id: string;
  displayName: string;
}

export interface PluginQuestion {
  id: string;
  kind: QuestionKind;
  name: string;
  displayName: string;
  version: string;
  description?: string;
  source?: string;
  from?: string;
  reasons?: string[];
  scope: string;
  grants: plugin.Grant[] | null;
  components?: ComponentsQuestion;
}

export interface PluginTexts {
  label: string;
  title: string;
  body?: string;
  confirmLabel?: string;
  typeToConfirm?: string;
}

export interface PreviewChange {
  path: string;
  op: string;
  before?: string;
  after?: string;
  hidden?: boolean;
}

export const PreviewOutcome = {
  PreviewChecked: "checked",
  PreviewRefused: "refused",
  PreviewUnchecked: "unchecked",
} as const;
export type PreviewOutcome = (typeof PreviewOutcome)[keyof typeof PreviewOutcome];

export const QuestionKind = {
  QuestionDowngrade: "downgrade",
  QuestionInstall: "install",
  QuestionReview: "review",
  QuestionUpgrade: "upgrade",
} as const;
export type QuestionKind = (typeof QuestionKind)[keyof typeof QuestionKind];

export const RefusalCode = {
  RefusedAmbiguous: "ambiguous",
  RefusedBusy: "busy",
  RefusedChanged: "changed",
  RefusedContext: "context",
  RefusedDisabled: "disabled",
  RefusedEvaluation: "evaluation",
  RefusedInput: "input",
  RefusedInvalid: "invalid",
  RefusedNoAction: "gone",
  RefusedObject: "object",
  RefusedPermission: "permission",
  RefusedPlugin: "plugin",
  RefusedReadOnly: "readOnly",
  RefusedReloaded: "reloaded",
  RefusedRevision: "revision",
  RefusedTemplate: "template",
  RefusedTyped: "typed",
  RefusedUnavailable: "unavailable",
  RefusedUnsupported: "unsupported",
} as const;
export type RefusalCode = (typeof RefusalCode)[keyof typeof RefusalCode];

export interface SpawnOverridesDTO {
  image?: string;
  mountPath?: string;
  readOnly?: boolean;
  activeDeadlineSeconds?: number;
  resources?: config.ResourceReqs;
  nodeSelector?: Record<string, string>;
  tolerations?: Record<string, unknown>[];
}

export interface SpawnRequestDTO {
  contextName: string;
  namespace: string;
  pvcName: string;
  overrides?: SpawnOverridesDTO;
}

export interface SpawnResult {
  id: string;
  namespace: string;
  podName: string;
}

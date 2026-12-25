// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface ForwardSpec {
  id: string;
  contextName: string;
  namespace: string;
  targetKind: TargetKind;
  targetName: string;
  targetGVR?: string;
  localPort: number;
  address?: string;
  remotePort: number;
  enabled: boolean;
  status: ForwardStatus;
  podName?: string;
  podPort?: number;
  error?: string;
}

export const ForwardStatus = {
  StatusActive: "active",
  StatusConnecting: "connecting",
  StatusFailed: "failed",
  StatusReconnecting: "reconnecting",
  StatusStopped: "stopped",
  StatusTargetGone: "target-gone",
  StatusWaiting: "waiting",
} as const;
export type ForwardStatus = (typeof ForwardStatus)[keyof typeof ForwardStatus];

export const TargetKind = {
  TargetKindPod: "pod",
  TargetKindSelector: "selector",
  TargetKindStatefulPod: "statefulpod",
} as const;
export type TargetKind = (typeof TargetKind)[keyof typeof TargetKind];

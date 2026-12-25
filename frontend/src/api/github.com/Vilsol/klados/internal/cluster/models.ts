// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface APIResource {
  gvr: string;
  kind: string;
  namespaced: boolean;
  subresources: ResourceSubresources;
  printerColumns?: AdditionalPrinterColumn[];
  scaleSpec?: ScaleSubresourceSpec;
  unlisted?: boolean;
}

export interface AdditionalPrinterColumn {
  name: string;
  type: string;
  format?: string;
  description?: string;
  priority: number;
  jsonPath: string;
}

export const ConnectionStatus = {
  StatusConnected: 2,
  StatusConnecting: 1,
  StatusDisconnected: 0,
  StatusError: 3,
} as const;
export type ConnectionStatus = (typeof ConnectionStatus)[keyof typeof ConnectionStatus];

export interface KubeContext {
  id: string;
  name: string;
  displayName: string;
  sourceLabel?: string;
  cluster: string;
  user: string;
  namespace: string;
  status: ConnectionStatus;
  problem?: Problem;
  serverVersion: string;
  provider: string;
  sourcePath: string;
  isDefault: boolean;
  clusterSourcePath?: string;
  userSourcePath?: string;
  forForwards?: boolean;
  byHand?: boolean;
  unverified?: Unverified;
}

export interface Problem {
  kind: ProblemKind;
  message: string;
}

export const ProblemKind = {
  ProblemCertificate: "certificate",
  ProblemCredentials: "credentials",
  ProblemForbidden: "forbidden",
  ProblemKubeconfig: "kubeconfig",
  ProblemServer: "server",
  ProblemUnauthorized: "unauthorized",
  ProblemUnreachable: "unreachable",
} as const;
export type ProblemKind = (typeof ProblemKind)[keyof typeof ProblemKind];

export interface ResourceSubresources {
  scale: boolean;
  status: boolean;
}

export interface ScaleSubresourceSpec {
  specReplicasPath: string;
  statusReplicasPath: string;
}

export interface SourceError {
  path: string;
  context?: string;
  error: string;
}

export const Unverified = {
  UnverifiedByKubeconfig: "kubeconfig",
  UnverifiedBySettings: "settings",
} as const;
export type Unverified = (typeof Unverified)[keyof typeof Unverified];

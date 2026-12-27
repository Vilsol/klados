// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.
// What a type and its fields mean is written at the Go type of the same name.

export interface ClusterPrefs {
  readOnly?: boolean;
  compactRows?: boolean;
  accentColor?: string;
  displayName?: string;
  metrics?: MetricsConfig;
  columnPrefs?: Record<string, GVRColumnPrefs | null>;
  favoriteNamespaces?: string[];
  savedFilters?: Record<string, SavedFilter[] | null>;
  volumeBrowser?: VolumeBrowserConfig;
  realtime?: ClusterRealtimeConfig;
  insecureSkipTLSVerify?: boolean;
}

export interface ClusterRealtimeConfig {
  loading?: LoadingConfig;
}

export interface ClusterSettingsPatch {
  displayName?: string | null;
  accentColor?: string | null;
  readOnly?: boolean | null;
  compactRows?: boolean | null;
  favoriteNamespaces?: string[] | null;
  prometheusUrl?: string | null;
  volumeBrowser?: VolumeBrowserConfig | null;
  metadataFirst?: boolean | null;
  fullSweep?: string | null;
  insecureSkipTLSVerify?: boolean | null;
}

export interface ColumnSettings {
  width?: number;
}

export interface ContainerStateColors {
  creating?: string;
  starting?: string;
  healthy?: string;
}

export interface GVRColumnPrefs {
  columns: Record<string, ColumnSettings> | null;
  order: string[] | null;
  sort?: SortPrefs;
  pinned?: string[];
  knownColumns?: string[];
}

export interface HeldContext {
  id?: string;
  doubt?: string[];
  contested?: string[];
}

export interface KnownContext {
  id: string;
  source: string;
  name: string;
  server?: string;
  user?: string;
  retired?: boolean;
  emptied?: boolean;
}

export interface LegacyContext {
  cluster?: unknown;
  metrics?: unknown;
  portForwards?: unknown;
  startupCluster?: boolean;
}

export interface LoadingConfig {
  metadataFirst?: boolean;
  fullSweep?: string;
}

export interface MetricsConfig {
  prometheusUrl?: string;
}

export interface NativeConfig {
  sizes?: Record<string, number>;
}

export interface ParkedOutcome {
  into?: string;
  discard?: boolean;
}

export interface ParkedSettings {
  settings?: string[];
  prometheusUrl?: boolean;
  forwards?: number;
  startupCluster?: boolean;
}

export interface RealtimeConfig {
  cacheBudgetBytes?: number;
  graceSeconds?: number;
  userColumns?: Record<string, UserColumn[] | null>;
  watchList?: boolean;
  loading?: LoadingConfig;
}

export interface ResolvedPrefs {
  theme: string;
  accentColor: string;
  fontSize: number;
  compactRows: boolean;
  readOnly: boolean;
  heldReadOnly?: boolean;
  terminalWebGL: boolean;
  metrics?: MetricsConfig;
  columnPrefs?: Record<string, GVRColumnPrefs | null>;
  userColumns?: Record<string, UserColumn[] | null>;
  favoriteNamespaces?: string[];
  keybindings?: Record<string, string>;
  savedFilters?: Record<string, SavedFilter[] | null>;
  volumeBrowser: VolumeBrowserConfig;
  containerStateColors?: ContainerStateColors;
}

export interface ResourceReqs {
  requests?: Record<string, string>;
  limits?: Record<string, string>;
}

export interface SavedFilter {
  name: string;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  search?: string;
}

export interface SavedPortForward {
  id: string;
  namespace: string;
  resource: string;
  targetKind: string;
  targetName: string;
  targetGVR?: string;
  localPort: number;
  address?: string;
  remotePort: number;
  enabled: boolean;
}

export interface Snapshot {
  schemaVersion: number;
  theme: string;
  kubeconfigPaths: string[] | null;
  terminalWebGL: boolean;
  disabledPlugins?: string[];
  insecureRegistries?: string[];
  kladosColumns?: string[];
  insecureSkipTLSVerify?: boolean;
  tlsNotice?: TLSNotice;
  metrics?: Record<string, MetricsConfig | null>;
  columnPrefs?: Record<string, GVRColumnPrefs | null>;
  compactRows?: boolean;
  readOnly?: boolean;
  portForwards?: Record<string, SavedPortForward[] | null>;
  clusters?: Record<string, ClusterPrefs | null>;
  keybindings?: Record<string, string>;
  savedFilters?: Record<string, SavedFilter[] | null>;
  filterCopiesDropped?: boolean;
  startupBehavior?: string;
  startupCluster?: string;
  accentColor?: string;
  fontSize?: number;
  volumeBrowser?: VolumeBrowserConfig;
  containerStateColors?: ContainerStateColors;
  realtime?: RealtimeConfig;
  native?: NativeConfig;
  knownContexts?: KnownContext[];
  heldContextNames?: string[];
  heldContexts?: Record<string, HeldContext | null>;
  parkedOutcomes?: Record<string, ParkedOutcome | null>;
  legacyContexts?: Record<string, LegacyContext | null>;
}

export interface SortPrefs {
  column: string;
  direction: string;
}

export interface TLSNotice {
  kept?: string[];
  unread?: string[];
}

export interface UserColumn {
  id?: string;
  name: string;
  expr: string;
  renderType?: string;
  width?: number;
  align?: string;
  hidden?: boolean;
  sortExpr?: string;
  inputs?: Record<string, string>;
}

export interface VolumeBrowserConfig {
  image?: string;
  mountPath?: string;
  readOnly?: boolean;
  activeDeadlineSeconds?: number;
  resources?: ResourceReqs;
  nodeSelector?: Record<string, string>;
  tolerations?: Record<string, unknown>[];
  promptBeforeSpawn?: boolean;
  orphanCleanupOnStartup?: string;
}

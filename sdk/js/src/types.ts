// PluginContext is passed to every UI component as the `ctx` prop. A member
// exists only when the manifest declares the permission it needs.
export interface PluginContext {
  cluster: {
    // Context id: the stable key of the cluster; empty while the context is
    // not listed.
    id: string
    // Kubeconfig context name, for display; two contexts may share one.
    name: string
    // How klados names the cluster: what the settings call it, or else the
    // context name, followed by what tells it from another listed context that
    // is called the same; empty while the context is not listed.
    displayName: string
    version: string
  }
  namespace: string
  k8s?: K8sContext
  logs?: LogsContext
  exec?: ExecContext
  storage?: StorageContext
  events?: EventsContext
}

// K8sContext is present when the plugin declares resource permissions; each
// call also needs the verb on that GVR.
export interface K8sContext {
  list(gvr: string, namespace?: string): Promise<KubernetesObject[]>
  get(gvr: string, namespace: string, name: string): Promise<KubernetesObject>
  // SNAPSHOT_BEGIN, one ADDED per existing object, SNAPSHOT_END, then
  // changes; a reconnect starts again from SNAPSHOT_BEGIN. The server ends the
  // watch (onError) when the scope holds more than 2,000 objects (use a list
  // column instead). Returns the unsubscribe function.
  watch(gvr: string, namespace: string, cb: (event: WatchEvent) => void, onError?: (error: Error) => void): () => void
}

export interface LogsContext {
  // Returns the stream id; the lines arrive over the host's log WebSocket.
  stream(pod: string, namespace: string, container: string, opts?: {follow?: boolean; previous?: boolean; tailLines?: number}): Promise<string>
  stop(streamId: string): Promise<void>
}

export interface ExecContext {
  // Returns the session id.
  open(pod: string, namespace: string, container: string, shell?: string): Promise<string>
  close(sessionId: string): Promise<void>
}

export interface StorageContext {
  get(key: string): Promise<string>
  set(key: string, value: string): Promise<void>
  delete(key: string): Promise<void>
}

export interface EventsContext {
  // Lifecycle events only: cluster:connected, cluster:disconnected,
  // cluster:activated, cluster:deactivated, namespace:changed. The payload
  // is a ClusterEvent.
  subscribe(eventName: string, cb: (payload: unknown) => void): () => void
}

// ClusterEvent is the payload of the lifecycle events.
export interface ClusterEvent {
  // Context id.
  context: string
  // Kubeconfig context name, for display.
  contextName: string
  // The selected namespace; namespace:changed only.
  namespace?: string
}

// KubernetesObject is an unstructured Kubernetes object. It never carries
// enricher output: only the server's column and overview expressions see it,
// as plugins.<pluginKey> (the plugin name in camelCase), and a list column
// component receives their results as value and inputs.
export interface KubernetesObject {
  apiVersion?: string
  kind?: string
  metadata?: ObjectMeta
  spec?: Record<string, unknown>
  status?: Record<string, unknown>
  [key: string]: unknown
}

export interface ObjectMeta {
  name?: string
  namespace?: string
  labels?: Record<string, string>
  annotations?: Record<string, string>
  uid?: string
  resourceVersion?: string
  creationTimestamp?: string
  [key: string]: unknown
}

export interface WatchEvent {
  type: 'SNAPSHOT_BEGIN' | 'SNAPSHOT_END' | 'ADDED' | 'MODIFIED' | 'DELETED'
  object?: KubernetesObject
  // Set when object holds only apiVersion, kind, metadata and the fields its
  // load step's selector fixes (a metadata-first load); the
  // full object follows as MODIFIED. Absent for full objects.
  partial?: boolean
}

// ObjectRef names the object a list cell or menu item belongs to.
export interface ObjectRef {
  context: string
  gvr: string
  namespace: string
  name: string
  uid: string
}

// ListColumnProps are the props of a list column component (manifest
// extensions.listColumns). value is the column's expr evaluated on the
// server, inputs its declared inputs (the only place a component sees enricher
// output, read by those expressions as plugins.<pluginKey>); object is only set for columns that
// declare needsObject, and only for visible rows.
export interface ListColumnProps<V = unknown, I extends Record<string, unknown> = Record<string, unknown>> {
  value: V | undefined
  inputs: I
  ref: ObjectRef
  ctx: PluginContext
  object?: KubernetesObject
}

// ContextMenuItemProps are the props of a row context-menu item component.
export interface ContextMenuItemProps {
  ref: ObjectRef
  ctx: PluginContext
  resource: KubernetesObject
  onclose: () => void
}

// DetailTabProps are the props passed to a detail tab Svelte component.
export interface DetailTabProps {
  resource: KubernetesObject
  ctx: PluginContext
}

// CommandProps are the props passed to a command Svelte component.
export interface CommandProps {
  ctx: PluginContext
}

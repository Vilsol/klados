export interface PluginObjectRef {
  context: string;
  gvr: string;
  namespace: string;
  name: string;
  uid: string;
}

export function objectRef(context: string, gvr: string, obj: unknown): PluginObjectRef {
  const m = (obj as {metadata?: {namespace?: string; name?: string; uid?: string}} | undefined)?.metadata;
  return {context, gvr, namespace: m?.namespace ?? "", name: m?.name ?? "", uid: m?.uid ?? ""};
}

// Web-transport facade for klados.v1.ClusterService.

import { cluster, fromJsonBytes } from "$lib/transport/clients";

export function ListContexts() {
    return cluster.listContexts({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function Connect(contextName: string) {
    return cluster.connect({ context: contextName }).then(() => undefined);
}

export function Visit(contextName: string) {
    return cluster.visit({ context: contextName }).then(() => undefined);
}

export function Disconnect(contextName: string) {
    return cluster.disconnect({ context: contextName }).then(() => undefined);
}

export function Activate(contextName: string) {
    return cluster.activate({ context: contextName }).then(() => undefined);
}

export function Deactivate(contextName: string) {
    return cluster.deactivate({ context: contextName }).then(() => undefined);
}

export function ListNamespaces(contextName: string) {
    return cluster.listNamespaces({ context: contextName }).then((r) => r.values);
}

export function SwitchNamespace(contextName: string, $namespace: string) {
    return cluster.switchNamespace({ context: contextName, namespace: $namespace }).then(() => undefined);
}

export function GetActiveNamespace(contextName: string) {
    return cluster.getActiveNamespace({ context: contextName }).then((r) => r.namespace);
}

export function CreateNamespace(contextName: string, name: string) {
    return cluster.createNamespace({ context: contextName, name }).then(() => undefined);
}

export function DeleteNamespace(contextName: string, name: string) {
    return cluster.deleteNamespace({ context: contextName, name }).then(() => undefined);
}

export function AddKubeconfigPath(path: string) {
    return cluster.addKubeconfigPath({ path }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function ImportKubeconfigContent(content: string) {
    return cluster.importKubeconfigContent({ content }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function RemoveKubeconfigPath(path: string) {
    return cluster.removeKubeconfigPath({ path }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function PreviewKubeconfigRemoval(path: string) {
    return cluster.previewKubeconfigRemoval({ path }).then((r) => r.text);
}

export function DeleteKubeconfigCopy(path: string) {
    return cluster.deleteKubeconfigCopy({ path }).then(() => undefined);
}

export function ListKubeconfigIssues() {
    return cluster.listKubeconfigIssues({}).then((r) => fromJsonBytes(r.resultJson));
}

export function ApplyParkedState(name: string, context: string) {
    return cluster.applyParkedState({ name, context }).then(() => undefined);
}

export function DiscardParkedState(name: string) {
    return cluster.discardParkedState({ name }).then(() => undefined);
}

export function DismissTLSNotice() {
    return cluster.dismissTLSNotice({}).then(() => undefined);
}

export function PreviewParkedState(name: string, context?: string) {
    return cluster.previewParkedState({ name, context: context ?? "" }).then((r) => fromJsonBytes(r.resultJson));
}

export function GetClusterInfo(ctxName: string) {
    return cluster.getClusterInfo({ context: ctxName }).then((r) => fromJsonBytes(r.resultJson));
}

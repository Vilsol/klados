// Web-transport facade for klados.v1.MetricsService.

import { metrics, fromJsonBytes } from "$lib/transport/clients";

export function GetCapabilities(clusterCtx: string) {
    return metrics.getCapabilities({ context: clusterCtx }).then((r) => fromJsonBytes(r.resultJson));
}

export function GetResourceMetrics(clusterCtx: string, gvr: string, $namespace: string, name: string, rangeMinutes: number) {
    return metrics
        .getResourceMetrics({ context: clusterCtx, gvr, namespace: $namespace, name, rangeMinutes })
        .then((r) => fromJsonBytes(r.resultJson));
}

export function GetListMetrics(clusterCtx: string, gvr: string, $namespace: string) {
    return metrics
        .getListMetrics({ context: clusterCtx, gvr, namespace: $namespace })
        .then((r) => fromJsonBytes(r.resultJson));
}

export function GetPluginMetrics(clusterCtx: string, gvr: string, $namespace: string, name: string, rangeMinutes: number) {
    return metrics
        .getPluginMetrics({ context: clusterCtx, gvr, namespace: $namespace, name, rangeMinutes })
        .then((r) => fromJsonBytes(r.resultJson));
}

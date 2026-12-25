// Web-transport facade for klados.v1.ResourceService.

import { type Json, resource, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";
import type { K8sObject } from "$lib/realtime/object-store.svelte";
import { CACHED_SAVE_REFUSED, fromCache } from "$lib/realtime/cache-marks";

const objectOf = (data: Json<Record<string, unknown> | null>) => (fromJsonBytes(data) ?? undefined) as K8sObject | undefined;

// A full replace (PUT), answered with the stored object, without klados'
// computed fields. base is the object the edit started from; neither it nor obj
// may come from the realtime cache (lib/realtime/cache-marks.ts).
export function UpdateResourceRaw(contextName: string, gvr: string, $namespace: string, obj: Record<string, unknown>, base?: Record<string, unknown>) {
    if (fromCache(obj) || fromCache(base)) {
        return Promise.reject(new Error(CACHED_SAVE_REFUSED));
    }
    return resource
        .updateResourceRaw({ context: contextName, gvr, namespace: $namespace, objectJson: toJsonBytes(obj) })
        .then((r) => objectOf(r.resultJson));
}

export function DeleteResource(contextName: string, gvr: string, $namespace: string, name: string) {
    return resource.deleteResource({ context: contextName, gvr, namespace: $namespace, name }).then(() => undefined);
}

export function ForceDeleteResource(contextName: string, gvr: string, $namespace: string, name: string) {
    return resource.forceDeleteResource({ context: contextName, gvr, namespace: $namespace, name }).then(() => undefined);
}

export function DeleteJobCascade(contextName: string, $namespace: string, name: string) {
    return resource.deleteJobCascade({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function DeleteJobOrphan(contextName: string, $namespace: string, name: string) {
    return resource.deleteJobOrphan({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function ExpandPVC(contextName: string, $namespace: string, name: string, newSize: string) {
    return resource.expandPVC({ context: contextName, namespace: $namespace, name, newSize }).then(() => undefined);
}

export function GetAllTemplateGVRs(contextName: string) {
    return resource.getAllTemplateGVRs({ context: contextName }).then((r) => r.values);
}

export function GetDescriptors() {
    return resource.getDescriptors({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

// The object with klados' computed fields (enrichers, plugins) injected, for
// display panels that evaluate CEL against them. Never edit or copy it.
export function GetResource(contextName: string, gvr: string, $namespace: string, name: string) {
    return resource.getResource({ context: contextName, gvr, namespace: $namespace, name }).then((r) => objectOf(r.resultJson));
}

// The object exactly as the API server has it: what every editor, YAML view
// and copy works on, since a save is a full replace.
export function GetResourceRaw(contextName: string, gvr: string, $namespace: string, name: string) {
    return resource.getResourceRaw({ context: contextName, gvr, namespace: $namespace, name }).then((r) => objectOf(r.resultJson));
}

// Texts to begin a new object with, in the namespace if its kind has them.
export function GetTemplates(contextName: string, gvr: string, $namespace: string) {
    return resource.getTemplates({ context: contextName, gvr, namespace: $namespace }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function ListAPIResources(contextName: string) {
    return resource.listAPIResources({ context: contextName }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function ListResources(contextName: string, gvr: string, $namespace: string) {
    return resource
        .listResourcesWithVersion({ context: contextName, gvr, namespace: $namespace })
        .then((r) => (fromJsonBytes(r.itemsJson) ?? []) as K8sObject[]);
}

export function PauseRollout(contextName: string, $namespace: string, name: string) {
    return resource.pauseRollout({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function ResumeRollout(contextName: string, $namespace: string, name: string) {
    return resource.resumeRollout({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function RestartResource(contextName: string, gvr: string, $namespace: string, name: string) {
    return resource.restartResource({ context: contextName, gvr, namespace: $namespace, name }).then(() => undefined);
}

export function RollbackToRevision(contextName: string, gvr: string, $namespace: string, name: string, revision: number) {
    return resource
        .rollbackToRevision({ context: contextName, gvr, namespace: $namespace, name, revision: BigInt(revision) })
        .then(() => undefined);
}

export function ScaleResource(contextName: string, gvr: string, $namespace: string, name: string, replicas: number) {
    return resource.scaleResource({ context: contextName, gvr, namespace: $namespace, name, replicas }).then(() => undefined);
}

export function SuspendCronJob(contextName: string, $namespace: string, name: string) {
    return resource.suspendCronJob({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function ResumeCronJob(contextName: string, $namespace: string, name: string) {
    return resource.resumeCronJob({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

export function TriggerCronJob(contextName: string, $namespace: string, name: string) {
    return resource.triggerCronJob({ context: contextName, namespace: $namespace, name }).then(() => undefined);
}

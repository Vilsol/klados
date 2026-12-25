// Web-transport facade for klados.v1.VolumeBrowserService.

import { volumebrowser, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";
import type { SpawnRequestDTO } from "./models";

export function Spawn(req: SpawnRequestDTO) {
    return volumebrowser.spawn({ requestJson: toJsonBytes(req) }).then((r) => fromJsonBytes(r.resultJson));
}

export function Stop(id: string) {
    return volumebrowser.stop({ id }).then(() => undefined);
}

export function Replace(id: string, req: SpawnRequestDTO) {
    return volumebrowser.replace({ id, requestJson: toJsonBytes(req) }).then((r) => fromJsonBytes(r.resultJson));
}

export function AttachTab(id: string, tabID: string) {
    return volumebrowser.attachTab({ id, tabId: tabID }).then(() => undefined);
}

export function CleanupOrphans(contextName: string, asked: string[] = []) {
    return volumebrowser.cleanupOrphans({ context: contextName, asked }).then(() => undefined);
}

export function TriggerOrphanScan(contextName: string) {
    return volumebrowser.triggerOrphanScan({ context: contextName }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

// Web-transport facade for klados.v1.DrainService.

import { drain } from "$lib/transport/clients";

export function ListActive(contextName: string) {
    return drain.listActive({ context: contextName }).then((r) => r.values);
}

export function CordonNode(contextName: string, nodeName: string) {
    return drain.cordonNode({ context: contextName, nodeName }).then(() => undefined);
}

export function UncordonNode(contextName: string, nodeName: string) {
    return drain.uncordonNode({ context: contextName, nodeName }).then(() => undefined);
}

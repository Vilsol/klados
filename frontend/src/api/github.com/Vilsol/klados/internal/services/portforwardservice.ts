// Web-transport facade for klados.v1.PortForwardService.

import { portforward, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";

export function StartForward(contextName: string, $namespace: string, targetKind: string, targetName: string, targetGVR: string, localPort: number, remotePort: number) {
    return portforward
        .startForward({
            context: contextName,
            namespace: $namespace,
            targetKind,
            targetName,
            targetGvr: targetGVR,
            localPort,
            remotePort,
        })
        .then((r) => fromJsonBytes(r.resultJson));
}

export function StopForward(forwardID: string) {
    return portforward.stopForward({ forwardId: forwardID }).then(() => undefined);
}

export function ConnectSavedForward(ctxName: string, savedID: string) {
    return portforward.connectSavedForward({ context: ctxName, savedId: savedID }).then((r) => fromJsonBytes(r.resultJson));
}

export function ListForwards(contextName: string) {
    return portforward.listForwards({ context: contextName }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function RemoveSavedPortForward(ctxName: string, id: string) {
    return portforward.removeSavedPortForward({ context: ctxName, savedId: id }).then(() => undefined);
}

export function SetPortForwardEnabled(ctxName: string, id: string, enabled: boolean) {
    return portforward.setPortForwardEnabled({ context: ctxName, id, enabled }).then(() => undefined);
}

export function ListSavedPortForwards(ctxName: string) {
    return portforward.listSavedPortForwards({ context: ctxName }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

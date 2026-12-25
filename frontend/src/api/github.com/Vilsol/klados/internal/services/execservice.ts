// Web-transport facade for klados.v1.ExecService.

import { exec } from "$lib/transport/clients";

export function OpenExecSession(ctxName: string, ns: string, podName: string, container: string, shell: string) {
    return exec
        .openExecSession({ context: ctxName, namespace: ns, podName, container, shell })
        .then((r) => r.sessionId);
}

export function CloseExecSession(sessionID: string) {
    return exec.closeExecSession({ sessionId: sessionID }).then(() => undefined);
}

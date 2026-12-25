// Web-transport facade for klados.v1.LogService.

import { log } from "$lib/transport/clients";

type LogOptions = { container?: string; follow?: boolean; previous?: boolean; tailLines?: number; timestamps?: boolean };

export function StartLogStream(ctxName: string, ns: string, podName: string, opts: LogOptions = {}) {
    return log
        .startLogStream({
            context: ctxName,
            namespace: ns,
            podName,
            options: {
                ...opts,
                tailLines: opts.tailLines === undefined ? undefined : BigInt(opts.tailLines),
            },
        })
        .then((r) => r.streamId);
}

export function StopLogStream(streamID: string) {
    return log.stopLogStream({ streamId: streamID }).then(() => undefined);
}

// @ts-nocheck
// Web-transport facade for klados.v1.DrainService.

import { drain } from "$lib/transport/clients";
import { DrainOutcome as Outcome } from "../../../../../../gen/klados/v1/drain_pb";

/**
 * How a drain ended, as in the drain:ended event.
 * @typedef {"succeeded" | "failed" | "cancelled" | "read-only" | "disconnected"} DrainOutcome
 * @typedef {{active: boolean, log: string[], droppedLines: number, outcome: DrainOutcome | null, message: string, podsLeft: {namespace: string, name: string, reason: string}[]}} DrainReport
 */

const outcomes = {
    [Outcome.SUCCEEDED]: "succeeded",
    [Outcome.FAILED]: "failed",
    [Outcome.CANCELLED]: "cancelled",
    [Outcome.READ_ONLY]: "read-only",
    [Outcome.DISCONNECTED]: "disconnected",
};

export function StartDrain(contextName, nodeName) {
    return drain.startDrain({ context: contextName, nodeName }).then(() => undefined);
}

export function CancelDrain(contextName, nodeName) {
    return drain.cancelDrain({ context: contextName, nodeName }).then(() => undefined);
}

export function IsActive(contextName, nodeName) {
    return drain.isActive({ context: contextName, nodeName }).then((r) => r.active);
}

export function ListActive(contextName) {
    return drain.listActive({ context: contextName }).then((r) => r.values);
}

/**
 * The node's last drain since klados started; null when there was none.
 * @returns {Promise<DrainReport | null>}
 */
export function GetReport(contextName, nodeName) {
    return drain.getReport({ context: contextName, nodeName }).then((r) =>
        r.known ? { active: r.active, log: r.log, droppedLines: r.droppedLines, outcome: outcomes[r.outcome] ?? null, message: r.message, podsLeft: r.podsLeft } : null,
    );
}

export function CordonNode(contextName, nodeName) {
    return drain.cordonNode({ context: contextName, nodeName }).then(() => undefined);
}

export function UncordonNode(contextName, nodeName) {
    return drain.uncordonNode({ context: contextName, nodeName }).then(() => undefined);
}

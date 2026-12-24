// @ts-nocheck
// Web-transport facade for klados.v1.PluginService.

import { plugin, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";

/**
 * What klados asks before a plugin may do what it asks for
 * (services.PluginQuestion). name, displayName, version and description are the
 * plugin's own words, and must be drawn as such.
 * @typedef {{
 *   text: string,
 *   level: "danger" | "change" | "other" | "read",
 *   keys: string[],
 *   new?: boolean,
 *   uses?: string[],
 *   unused?: string[],
 * }} PluginGrant
 * @typedef {{
 *   id: string,
 *   kind: "install" | "upgrade" | "downgrade" | "review",
 *   name: string,
 *   displayName: string,
 *   version: string,
 *   description?: string,
 *   source?: string,
 *   from?: string,
 *   reasons?: string[],
 *   scope: string,
 *   grants: PluginGrant[] | null,
 *   components?: {count: number, trusted: boolean, text: string},
 * }} PluginQuestion
 * @typedef {{question?: PluginQuestion, installed?: {name: string, version: string, from?: string}}} PluginAnswer
 */

/** @returns {PluginAnswer} */
function consentAnswer(r) {
    return {
        question: r.questionJson.length ? fromJsonBytes(r.questionJson) : undefined,
        installed: r.installedJson.length ? fromJsonBytes(r.installedJson) : undefined,
    };
}

export function InvokeCommand(context, pluginName, commandID) {
    return plugin.invokeCommand({ context, pluginName, commandId: commandID }).then(() => undefined);
}

const actionStatuses = ["", "ok", "sent", "confirm", "refused", "error", "uncertain", "running"];
const actionRefusals = [
    "", "invalid", "plugin", "reloaded", "template", "revision", "gone", "ambiguous", "context", "unavailable",
    "readOnly", "permission", "object", "disabled", "changed", "typed", "unsupported", "busy", "evaluation", "input",
];

/** An id for one click: the same for a retry of it and for its confirmation. */
export function newInvocation() {
    // crypto.randomUUID exists in secure contexts only, and serve mode is often plain HTTP.
    return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

/**
 * The question of a plugin's action. All but pluginTexts is the host's word and
 * must be drawn, above the plugin's texts and apart from them.
 * @typedef {{
 *   id: string,
 *   plugin: string,
 *   cluster: string,
 *   target?: {gvr: string, kind?: string, namespace?: string, name: string},
 *   targetUid?: string,
 *   danger?: boolean,
 *   preview?: "show" | "offer",
 *   effect: {kind: string, text: string, count?: number, creates?: boolean, mode?: string, subresource?: string, propagation?: string, command?: string},
 *   pluginTexts: {label: string, title: string, body?: string, confirmLabel?: string, typeToConfirm?: string},
 * }} ActionConfirmation
 */

/**
 * What an action would change, for the user alone. `changes` are those to an
 * object that exists (none: nothing changes), `object` is the YAML of one that
 * would be made. `why` explains any outcome but "checked"; with "unchecked" the
 * cluster did not tell, and the change is what klados computed. Confirming
 * after a preview is refused ("changed") once anything it told of is not so.
 * @typedef {{
 *   outcome: "checked" | "refused" | "unchecked",
 *   why?: string,
 *   changes?: {path: string, op: "add" | "remove" | "change", before?: string, after?: string, hidden?: boolean}[],
 *   more?: number,
 *   object?: string,
 *   cut?: boolean,
 * }} ActionPreview
 */

/**
 * @typedef {{
 *   time: string, action: string, kind: string, context: string, cluster: string,
 *   gvr?: string, namespace?: string, name?: string, uid?: string,
 *   changes?: string[], confirmed?: boolean, undo?: boolean, status: string, refusal?: string,
 * }} RecentAction
 */

/** @typedef {{status: string, refusal: string, message: string, confirmation: ActionConfirmation | null, perform: any, success: any, undoSeconds: number, fieldErrors: Record<string, string>, operation: string}} ActionAnswer */

/**
 * What a plugin's command goes on with after it was answered. `label` and
 * `message` are the plugin's words, and to be drawn as such; the rest is klados'.
 * `status` is "running" until it ended, then RunAction's or "cancelled", and
 * `result` says how. `fraction` is missing when the plugin does not tell how much is
 * done, and `waits` says why it does not go on now.
 * @typedef {{
 *   id: string, plugin: string, title: string, label: string, context: string, cluster: string,
 *   target?: {gvr: string, kind?: string, namespace?: string, name: string},
 *   status: "running" | "ok" | "sent" | "error" | "refused" | "uncertain" | "cancelled", refusal?: string,
 *   started: string, ended?: string, steps: number, fraction?: number, message?: string, waits?: string,
 *   whole?: boolean, cancelling?: boolean, did?: string, result?: string,
 * }} Operation
 */

function actionAnswer(r) {
    return {
        status: actionStatuses[r.status] || "uncertain",
        refusal: actionRefusals[r.refusal] ?? "",
        message: r.message,
        confirmation: fromJsonBytes(r.confirmationJson),
        perform: fromJsonBytes(r.performJson),
        success: fromJsonBytes(r.successJson),
        undoSeconds: r.undoSeconds,
        fieldErrors: r.fieldErrors,
        operation: r.operationId,
    };
}

function actionRequest({ invocation, panel, action, row, input, confirms = "", typed = "" }) {
    return { invocationId: invocation, panel, action, row, inputJson: toJsonBytes(input), confirms, typed };
}

/**
 * Does what the user chose in a plugin's panel (docs/PLUGIN_UI.md, 4.10.5).
 * With status "confirm" nothing happened yet: show `confirmation`, then call
 * again with the same request, `confirms: confirmation.id` and, where asked for,
 * `typed`. The answer may be another question, with an id of its own. If the
 * call itself fails, the action may have run: the same request again tells.
 * With `undoSeconds`, what was done can be reverted for so long (UndoAction).
 * `success.toast` says first, in klados' words, what changed on the cluster.
 * With status "running" it goes on as the operation of that id (ListOperations).
 * @param {{
 *   invocation: string,
 *   panel: {pluginName: string, slot: string, templateId: string, context: string, revision: bigint, targetUid?: string},
 *   action: string,
 *   row?: {namespace?: string, name: string, uid: string, version: bigint},
 *   input?: Record<string, unknown>,
 *   confirms?: string,
 *   typed?: string,
 * }} request
 * @returns {Promise<ActionAnswer>}
 */
export function RunAction(request) {
    return plugin.runAction(actionRequest(request)).then(actionAnswer);
}

/**
 * Reverts the invocation `undoes`, as an action of its own: `invocation` is a
 * new id, and the answer is RunAction's, a question included: klados asks when
 * what the plugin calls undo does not bring back what was there.
 * @param {{invocation: string, undoes: string, confirms?: string}} request
 * @returns {Promise<ActionAnswer>}
 */
export function UndoAction({ invocation, undoes, confirms = "" }) {
    return plugin.runAction({ invocationId: invocation, undoes, confirms }).then(actionAnswer);
}

/**
 * What confirming would change, for a question whose `preview` is set: the
 * request that confirms it, or UndoAction's. Changes nothing. It may take
 * seconds: show the question first, and ask for a preview only for one that is
 * shown. With a status other than "ok" there is no
 * preview, and `message` says why.
 * @param {Parameters<typeof RunAction>[0] | Parameters<typeof UndoAction>[0]} request
 * @returns {Promise<ActionAnswer & {preview: ActionPreview | null}>}
 */
export function PreviewAction(request) {
    const { invocation, undoes, confirms } = request;
    return plugin
        .previewAction(undoes ? { invocationId: invocation, undoes, confirms } : actionRequest(request))
        .then((r) => ({ ...actionAnswer(r), preview: fromJsonBytes(r.previewJson) }));
}

/**
 * The whole of a text that a panel's model has the beginning of: a code block's
 * with `size`, by its key `k`. Rejects when the state `panel` names is not known
 * any more; ask with the revision that is shown by then.
 * @param {Parameters<typeof RunAction>[0]["panel"]} panel
 * @param {string} key
 * @returns {Promise<string>}
 */
export function PanelText(panel, key) {
    return plugin.panelText({ panel, key }).then((r) => r.text);
}

/**
 * A value of a Secret, in base64, that the state `panel` names offers to reveal.
 * Only for the user's click: the server writes down each call. `copy` says that
 * it goes to the clipboard and is not shown.
 * @param {Parameters<typeof RunAction>[0]["panel"]} panel
 * @param {{namespace?: string, name?: string, key?: string, copy: boolean}} secret
 * @returns {Promise<string>}
 */
export function RevealSecret(panel, secret) {
    return plugin.revealSecret({ panel, ...secret }).then((r) => r.base64);
}

/**
 * A plugin's newest 100 actions that changed a cluster, or were to, the newest first.
 * @returns {Promise<RecentAction[]>}
 */
export function ListRecentActions(name) {
    return plugin.listRecentActions({ name }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

/**
 * The operations of all plugins: those that run and the last that ended, the
 * newest first. The event plugin:operations says that they changed.
 * @returns {Promise<Operation[]>}
 */
export function ListOperations() {
    return plugin.listOperations({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

/** Has an operation stop when the step in progress is done; one that ended stays as it is. */
export function CancelOperation(id) {
    return plugin.cancelOperation({ id }).then(() => undefined);
}

export function ReloadPlugin(name) {
    return plugin.reloadPluginManual({ name }).then(() => undefined);
}

export function ReloadPluginManual(name) {
    return plugin.reloadPluginManual({ name }).then(() => undefined);
}

export function EnablePlugin(name) {
    return plugin.enablePlugin({ name }).then(() => undefined);
}

export function DisablePlugin(name) {
    return plugin.disablePlugin({ name }).then(() => undefined);
}

export function UninstallPlugin(name) {
    return plugin.uninstallPlugin({ name }).then(() => undefined);
}

/**
 * @param {string} path
 * @returns {Promise<PluginAnswer>}
 */
export function InstallPlugin(path) {
    return plugin.installPlugin({ path }).then(consentAnswer);
}

/**
 * Web-only: install a plugin archive uploaded from the browser.
 * @param {Uint8Array} data
 * @param {string} name
 */
export function InstallPluginArchive(data, name) {
    return plugin.installPlugin({ archiveData: data, archiveName: name }).then(consentAnswer);
}

/**
 * @param {string} name
 * @returns {Promise<PluginAnswer>}
 */
export function ReviewPlugin(name) {
    return plugin.reviewPlugin({ name }).then(consentAnswer);
}

/**
 * @param {string} id
 * @param {boolean} components also trusts the plugin's JavaScript with the whole of klados
 * @returns {Promise<PluginAnswer>}
 */
export function AgreeToPlugin(id, components) {
    return plugin.agreeToPlugin({ id, components }).then(consentAnswer);
}

/**
 * Has the lists of a kind show klados' own columns, whatever a plugin's descriptor says, or the plugin's again.
 * @param {string} gvr
 * @param {boolean} on
 */
export function UseKladosColumns(gvr, on) {
    return plugin.useKladosColumns({ gvr, on }).then(() => undefined);
}

/** @param {string} id */
export function DeclinePlugin(id) {
    return plugin.declinePlugin({ id }).then(() => undefined);
}

/**
 * @param {string} name
 * @param {boolean} on
 */
export function TrustPluginComponents(name, on) {
    return plugin.trustPluginComponents({ name, on }).then(() => undefined);
}

/**
 * @param {string} name
 * @param {boolean} on
 */
export function DevelopPlugin(name, on) {
    return plugin.developPlugin({ name, on }).then(() => undefined);
}

export function PackPlugin(pluginDir) {
    return plugin.packPlugin({ pluginDir }).then((r) => r.archivePath);
}

export function SaveRegistryCredentials(host, username, password) {
    return plugin.saveRegistryCredentials({ host, username, password }).then(() => undefined);
}

export function AddInsecureRegistry(host) {
    return plugin.addInsecureRegistry({ host }).then(() => undefined);
}

export function EmitClusterEvent(eventName, payload) {
    const data = payload instanceof Uint8Array ? payload : toJsonBytes(payload);
    return plugin.emitClusterEvent({ eventName, payloadJson: data }).then(() => undefined);
}

export function GetPluginStorageKey(pluginName, key) {
    return plugin.getPluginStorageKey({ pluginName, key }).then((r) => r.value);
}

export function SetPluginStorageKey(pluginName, key, value) {
    return plugin.setPluginStorageKey({ pluginName, key, value }).then(() => undefined);
}

export function DeletePluginStorageKey(pluginName, key) {
    return plugin.deletePluginStorageKey({ pluginName, key }).then(() => undefined);
}

export function ListPluginStorageKeys(pluginName) {
    return plugin.listPluginStorageKeys({ name: pluginName }).then((r) => r.values);
}

export function ListPlugins() {
    return plugin.listPlugins({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginDescriptors() {
    return plugin.getPluginDescriptors({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginSidebarEntries() {
    return plugin.getPluginSidebarEntries({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginDetailTabs() {
    return plugin.getPluginDetailTabs({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginCommands() {
    return plugin.getPluginCommands({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginOverviewFields(gvr) {
    return plugin.getPluginOverviewFields({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginListColumns(gvr) {
    return plugin.getPluginListColumns({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginContextMenuItems(gvr) {
    return plugin.getPluginContextMenuItems({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginHeaderWidgets() {
    return plugin.getPluginHeaderWidgets({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginStatusBarWidgets() {
    return plugin.getPluginStatusBarWidgets({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginMetricQueries(gvr) {
    return plugin.getPluginMetricQueries({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginSettings(name) {
    return plugin.getPluginSettings({ name }).then((r) => r.value);
}

export function SetPluginSettings(name, settingsJSON) {
    return plugin.setPluginSettings({ name, settingsJson: settingsJSON }).then(() => undefined);
}

export function GetPluginSettingsSchema(name) {
    return plugin.getPluginSettingsSchema({ name }).then((r) => r.value);
}

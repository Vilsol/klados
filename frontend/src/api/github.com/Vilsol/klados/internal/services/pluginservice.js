// @ts-nocheck
// Web-transport facade for klados.v1.PluginService.

import { plugin, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";

export function InvokeCommand(context, pluginName, commandID) {
    return plugin.invokeCommand({ context, pluginName, commandId: commandID }).then(() => undefined);
}

const actionStatuses = ["", "ok", "sent", "confirm", "refused", "error", "uncertain"];
const actionRefusals = [
    "", "invalid", "plugin", "reloaded", "template", "revision", "gone", "ambiguous", "context", "unavailable",
    "readOnly", "permission", "object", "disabled", "changed", "typed", "unsupported", "busy", "evaluation",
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
 *   effect: {kind: string, text: string, count?: number, creates?: boolean, mode?: string, subresource?: string, propagation?: string, command?: string},
 *   pluginTexts: {label: string, title: string, body?: string, confirmLabel?: string, typeToConfirm?: string},
 * }} ActionConfirmation
 */

/**
 * Does what the user chose in a plugin's panel (docs/PLUGIN_UI.md, 4.10.5).
 * With status "confirm" nothing happened yet: show `confirmation`, then call
 * again with the same request, `confirms: confirmation.id` and, where asked for,
 * `typed`. The answer may be another question, with an id of its own. If the
 * call itself fails, the action may have run: the same request again tells.
 * @param {{
 *   invocation: string,
 *   panel: {pluginName: string, slot: string, templateId: string, context: string, revision: bigint, targetUid?: string},
 *   action: string,
 *   row?: {namespace?: string, name: string, uid: string, version: bigint},
 *   input?: Record<string, unknown>,
 *   confirms?: string,
 *   typed?: string,
 * }} request
 * @returns {Promise<{status: string, refusal: string, message: string, confirmation: ActionConfirmation | null, perform: any, success: any}>}
 */
export function RunAction({ invocation, panel, action, row, input, confirms = "", typed = "" }) {
    return plugin
        .runAction({ invocationId: invocation, panel, action, row, inputJson: toJsonBytes(input), confirms, typed })
        .then((r) => ({
            status: actionStatuses[r.status] || "uncertain",
            refusal: actionRefusals[r.refusal] ?? "",
            message: r.message,
            confirmation: fromJsonBytes(r.confirmationJson),
            perform: fromJsonBytes(r.performJson),
            success: fromJsonBytes(r.successJson),
        }));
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

export function InstallPlugin(path) {
    return plugin.installPlugin({ path }).then(() => undefined);
}

/**
 * Web-only: install a plugin archive uploaded from the browser.
 * @param {Uint8Array} data
 * @param {string} name
 */
export function InstallPluginArchive(data, name) {
    return plugin.installPlugin({ archiveData: data, archiveName: name }).then(() => undefined);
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
